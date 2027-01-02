import { ApiError } from "@/api/client"
import { eventsURL, getEvaluation, isRecordView, streamRefusal, type EvaluationView, type RecordView } from "./api"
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
  refusal: typeof streamRefusal
}
const sources: WatchSources = {
  overview: getEvaluation, stream: (url) => new EventSource(url), refusal: streamRefusal,
}
const pollEvery = 3000
/** How many times in a row, no new event between, a record may come damaged before the stream is given up. */
const maxFaults = 5
const firstRetry = 500
const slowestRetry = 8000
/** How long to wait before the nth retry in a row. */
const retryAfter = (n: number) => Math.min(firstRetry * 2 ** (n - 1), slowestRetry)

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
  let probe: AbortController | undefined
  // Retries since the last new event. A broken connection is retried for as
  // long as the page is open; a damaged record only so often. Opening a
  // stream proves neither past, as a damaged record opens each time.
  let breaks = 0
  let faults = 0
  let waitingAfterDamage = false
  /** The open stream, and what was taken, when a poll last found the service to have more. */
  let behind: { stream: Stream; taken: number } | undefined
  let streamStopped = false

  function change(patch: Partial<WatchState>) {
    if (stopped) return
    state = { ...state, ...patch }
    publish(state)
  }

  function closeStream() {
    if (retry !== undefined) clearTimeout(retry)
    retry = undefined
    waitingAfterDamage = false
    probe?.abort()
    probe = undefined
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

  /**
   * Whether the open stream brings nothing though the service has more for it,
   * events or the record's end, as two polls in a row found: a connection
   * broken behind a proxy gives no error.
   */
  function stalled({ record }: EvaluationView) {
    const before = behind
    const taken = lastTaken(state.taken)
    const more = record.events > taken || record.state === "complete" || record.state === "incomplete"
    behind = stream && more ? { stream, taken } : undefined
    return behind !== undefined && before?.stream === behind.stream && before.taken === taken
  }

  async function refresh() {
    const current = new AbortController()
    request = current
    try {
      const view = await input.overview(id, current.signal)
      if (stopped || current.signal.aborted || request !== current) return
      if (view.id !== id) throw new Error("概况的 Evaluation ID 不匹配")
      const recovered = state.overviewError !== undefined
      change({ overview: view, overviewError: undefined })
      const reason = noRecordReason(view)
      if (!streamStopped && reason) failStream(reason)
      // The service answers again: resume now, whether a retry is waited for
      // or the stream seems open, as a proxy may keep it open with its
      // service gone. Only a damaged record keeps its wait.
      else if (recovered && !streamStopped && !waitingAfterDamage) {
        change({ connection: "reconnecting", streamError: "服务恢复，从最后连续序号续接" })
        connect()
      } else if (stalled(view)) resumeBroken("事件流没有继续送达，尝试从最后连续序号续接")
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
    // Followed until the board is done and the stream is: while the stream is
    // still being resumed, the overview is what tells an unreadable record.
    if (!stopped && (!state.overview || !evaluationOver(state.overview.state) || state.overviewError || !streamStopped)) {
      poll = setTimeout(refresh, pollEvery)
    }
  }

  function resumeIn(delay: number, reason: string) {
    change({ connection: "reconnecting", streamError: reason })
    retry = setTimeout(connect, delay)
  }

  /** The connection broke, or could not be made: it is resumed however often that happens. */
  function resumeBroken(reason: string) {
    closeStream()
    resumeIn(retryAfter(++breaks), reason)
  }

  /** What came is damaged: it is asked for again, and given up if it stays so. */
  function resumeDamaged(reason: string) {
    closeStream()
    if (faults >= maxFaults) {
      failStream(reason + "；连续重试失败，请刷新页面重新回放。")
      return
    }
    waitingAfterDamage = true
    resumeIn(retryAfter(++faults), reason)
  }

  /** Stops the stream if the service refuses it for good. The next attempt to connect calls the question off. */
  async function stopIfRefused(url: string) {
    const current = new AbortController()
    probe = current
    const reason = await input.refusal(url, current.signal)
    if (stopped || probe !== current) return
    probe = undefined
    if (reason !== undefined) failStream(reason)
  }

  function connect() {
    closeStream()
    if (stopped || streamStopped) return
    const url = eventsURL(id, lastTaken(state.taken))
    let current: Stream
    try {
      current = input.stream(url)
    } catch {
      resumeBroken("无法建立事件流")
      return
    }
    stream = current
    const active = () => !stopped && !streamStopped && stream === current
    current.onopen = () => {
      if (active()) change({ connection: "connected", streamError: undefined })
    }
    current.onerror = () => {
      if (!active()) return
      // Closed for good, it was answered, but not with a stream: refused, or
      // by a proxy whose service is down. Else the network broke.
      const answered = current.readyState === 2
      resumeBroken(answered ? "事件流异常关闭，尝试从最后连续序号续接" : "事件流中断，尝试从最后连续序号续接")
      if (answered) void stopIfRefused(url)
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
          resumeDamaged("记录有序号缺口，从 #" + previous + " 续接")
          return
        }
        if (lastTaken(taken) > previous) breaks = faults = 0
        change({ taken, connection: "connected", streamError: undefined })
      } catch (error) {
        resumeDamaged(error instanceof Error ? error.message : String(error))
      }
    }
    current.addEventListener("end", (message) => {
      if (!active()) return
      try {
        const end: unknown = JSON.parse(message.data)
        if (!isRecordView(end) || !["complete", "incomplete"].includes(end.state)) throw new Error("记录结尾无效")
        const received = lastTaken(state.taken)
        // A record not all kept may hold fewer events than were streamed, never more.
        if (end.events > received || (end.state === "complete" && end.events < received)) throw new Error("记录的条数与已接收事件不一致")
        closeStream()
        streamStopped = true
        change({ connection: "ended", end, streamError: undefined })
      } catch (error) {
        resumeDamaged(error instanceof Error ? error.message : String(error))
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
