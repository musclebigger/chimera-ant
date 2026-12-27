import { ApiError } from "@/api/client"
import { eventsURL, getEvaluation, isRecordView, type EvaluationView, type RecordView } from "./api"
import { evaluationOver, lastTaken, nothingTaken, take, type Taken, type TraceEvent } from "./record"

export type Connection = "connecting" | "connected" | "reconnecting" | "ended" | "error"
export interface WatchState {
  id: string
  taken: Taken
  connection: Connection
  overview?: EvaluationView
  overviewError?: string
  streamError?: string
  end?: RecordView
}
interface Stream {
  readonly readyState: number
  onopen: ((event: Event) => void) | null
  onerror: ((event: Event) => void) | null
  onmessage: ((event: MessageEvent<string>) => void) | null
  addEventListener(type: "end", listener: (event: MessageEvent<string>) => void): void
  close(): void
}
export interface WatchSources {
  overview: typeof getEvaluation
  stream: (url: string) => Stream
}
const sources: WatchSources = { overview: getEvaluation, stream: (url) => new EventSource(url) }
const pollEvery = 3000
const maxRetries = 5

export const initialWatch = (id: string): WatchState => ({
  id, taken: nothingTaken, connection: "connecting",
})

function readEvent(message: MessageEvent<string>): TraceEvent {
  const ev = JSON.parse(message.data) as TraceEvent | null
  if (!ev || !Number.isSafeInteger(ev.seq) || ev.seq <= 0 || typeof ev.kind !== "string" ||
      typeof ev.time !== "string" || (message.lastEventId && message.lastEventId !== String(ev.seq)) ||
      [ev.evaluation, ev.space, ev.collaboration, ev.round, ev.agent, ev.data].some((v) => v !== undefined && typeof v !== "string")) {
    throw new Error("事件格式或序号无效")
  }
  return ev
}

/** One read-only subscription and an independent, cancellable overview poll.
 * The stream closing is not the Evaluation ending. All callbacks are scoped
 * to this instance; replacing a stream invalidates callbacks still queued.
 */
export function watchEvaluation(id: string, publish: (state: WatchState) => void, input: WatchSources = sources): () => void {
  let state = initialWatch(id)
  let stopped = false
  let stream: Stream | undefined
  let request: AbortController | undefined
  let poll: ReturnType<typeof setTimeout> | undefined
  let retry: ReturnType<typeof setTimeout> | undefined
  let retries = 0
  let streamStopped = false

  function change(patch: Partial<WatchState>) {
    if (stopped) return
    state = { ...state, ...patch }
    publish(state)
  }

  function closeStream() {
    if (retry !== undefined) clearTimeout(retry)
    retry = undefined
    const old = stream
    stream = undefined
    old?.close()
  }

  function failStream(reason: string) {
    closeStream()
    streamStopped = true
    change({ connection: "error", streamError: reason })
  }

  function noRecordReason(view: EvaluationView) {
    if (view.record.state === "unreadable") return view.record.problem || "记录不可读"
    if (view.record.state === "none" && evaluationOver(view.state)) return "这次回答没有留下记录"
    return undefined
  }

  async function refresh() {
    const current = new AbortController()
    request = current
    try {
      const view = await input.overview(id, current.signal)
      if (stopped || current.signal.aborted || request !== current) return
      if (view.id !== id) throw new Error("概况的 Evaluation ID 不匹配")
      change({ overview: view, overviewError: undefined })
      const reason = noRecordReason(view)
      if (!streamStopped && reason) failStream(reason)
    } catch (error) {
      if (stopped || current.signal.aborted || request !== current) return
      const reason = error instanceof Error ? error.message : String(error)
      change({ overviewError: reason })
      if (error instanceof ApiError && (error.status === 404 || error.status === 400)) {
        if (!streamStopped) failStream(reason)
        return
      }
    } finally {
      if (request === current) request = undefined
    }
    if (!stopped && (!state.overview || !evaluationOver(state.overview.state) || state.overviewError)) {
      poll = setTimeout(refresh, pollEvery)
    }
  }

  function reconnect(reason: string) {
    closeStream()
    if (stopped || streamStopped) return
    if (retries >= maxRetries) {
      failStream(reason + "；连续重试失败，请刷新页面重新回放。")
      return
    }
    retries++
    change({ connection: "reconnecting", streamError: reason })
    retry = setTimeout(connect, Math.min(500 * 2 ** (retries - 1), 8000))
  }

  function connect() {
    retry = undefined
    if (stopped || streamStopped) return
    let current: Stream
    try {
      current = input.stream(eventsURL(id, lastTaken(state.taken)))
    } catch {
      reconnect("无法建立事件流")
      return
    }
    stream = current
    const active = () => !stopped && !streamStopped && stream === current
    current.onopen = () => {
      if (active()) change({ connection: "connected", streamError: undefined })
    }
    current.onerror = () => {
      if (!active()) return
      // EventSource does not expose the HTTP status. The overview separately
      // reports missing/unreadable logs; a network break is not a 404.
      const reason = state.overview && noRecordReason(state.overview)
      if (reason) failStream(reason)
      else reconnect(current.readyState === 2 ? "事件流异常关闭，尝试从最后连续序号续接" : "事件流中断，尝试从最后连续序号续接")
    }
    current.onmessage = (message) => {
      if (!active()) return
      try {
        const ev = readEvent(message)
        const previous = lastTaken(state.taken)
        const taken = take(state.taken, id, ev)
        if (taken.foreign) {
          failStream(taken.foreign)
          return
        }
        if (ev.seq > previous + 1) {
          change({ taken })
          reconnect("记录有序号缺口，从 #" + previous + " 续接")
          return
        }
        if (lastTaken(taken) > previous) retries = 0
        change({ taken, connection: "connected", streamError: undefined })
      } catch (error) {
        reconnect(error instanceof Error ? error.message : String(error))
      }
    }
    current.addEventListener("end", (message) => {
      if (!active()) return
      try {
        const end: unknown = JSON.parse(message.data)
        if (!isRecordView(end) || !["complete", "incomplete"].includes(end.state)) throw new Error("记录结尾无效")
        if (end.state === "complete" && end.events !== lastTaken(state.taken)) throw new Error("完整记录的条数与已接收事件不一致")
        closeStream()
        streamStopped = true
        change({ connection: "ended", end, streamError: undefined })
      } catch (error) {
        reconnect(error instanceof Error ? error.message : String(error))
      }
    })
  }

  publish(state)
  void refresh()
  connect()
  return () => {
    stopped = true
    request?.abort()
    if (poll !== undefined) clearTimeout(poll)
    closeStream()
  }
}
