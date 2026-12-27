import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { ApiError } from "@/api/client"
import type { EvaluationView, RecordView } from "./api"
import { watchEvaluation, type WatchState } from "./watch"

class FakeStream {
  onopen: ((event: Event) => void) | null = null
  onerror: ((event: Event) => void) | null = null
  onmessage: ((event: MessageEvent<string>) => void) | null = null
  endListener?: (event: MessageEvent<string>) => void
  readyState = 0
  closed = false
  constructor(readonly url: string) {}
  addEventListener(_type: "end", listener: (event: MessageEvent<string>) => void) { this.endListener = listener }
  close() { this.closed = true }
  event(seq: number, evaluation?: string) {
    this.onmessage?.({ data: JSON.stringify({ seq, evaluation, kind: "text", time: "" }), lastEventId: String(seq) } as MessageEvent<string>)
  }
  end(record: RecordView) {
    this.endListener?.({ data: JSON.stringify(record) } as MessageEvent<string>)
  }
}
const view = (state: EvaluationView["state"], record: RecordView = { state: "live", events: 0 }): EvaluationView =>
  ({ id: "e1", submission: "s1", task: "task", state, record })

function harness(initial = view("running")) {
  const streams: FakeStream[] = []
  const changes: WatchState[] = []
  const overview = vi.fn(async () => initial)
  const stop = watchEvaluation("e1", (state) => changes.push(state), {
    overview, stream: (url) => { const s = new FakeStream(url); streams.push(s); return s },
  })
  return { streams, changes, overview, stop, current: () => changes[changes.length - 1] }
}

beforeEach(() => vi.useFakeTimers())
afterEach(() => { vi.clearAllTimers(); vi.useRealTimers() })

describe("watchEvaluation", () => {
  it("reconnects from the last contiguous event without clearing or repeating events", async () => {
    const h = harness()
    await vi.advanceTimersByTimeAsync(0)
    h.streams[0].onopen?.(new Event("open"))
    h.streams[0].event(1, "e1")
    h.streams[0].event(2, "e1")
    h.streams[0].readyState = 2
    h.streams[0].onerror?.(new Event("error"))
    expect(h.current().streamError).toContain("异常关闭")
    expect(h.current().connection).toBe("reconnecting")
    expect(h.streams[0].closed).toBe(true)
    await vi.advanceTimersByTimeAsync(500)
    expect(h.streams[1].url).toBe("/api/evaluations/e1/events?after=2")
    h.streams[0].event(3, "e1") // callback queued before close
    expect(h.current().taken.events).toHaveLength(2)
    h.streams[1].event(2, "e1")
    h.streams[1].event(3) // truly missing ID, for a historical event
    expect(h.current().taken.events.map((e) => e.seq)).toEqual([1, 2, 3])
    h.stop()
  })

  it("restarts after a gap at the last contiguous sequence and bounds persistent corrupt-stream retries", async () => {
    const h = harness()
    h.streams[0].event(1)
    h.streams[0].event(3)
    expect(h.current().taken.events).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(500)
    expect(h.streams[1].url).toContain("?after=1")
    for (const delay of [1000, 2000, 4000, 8000]) {
      h.streams[h.streams.length - 1].event(3)
      await vi.advanceTimersByTimeAsync(delay)
    }
    h.streams[h.streams.length - 1].event(3)
    expect(h.current().connection).toBe("error")
    expect(h.current().taken.events).toHaveLength(1)
    h.stop()
  })

  it.each(["scored", "failed"] as const)("continues polling after SSE end until board says %s", async (terminal) => {
    const complete = { state: "complete", events: 1 } as const
    const h = harness(view("answered", complete))
    await vi.advanceTimersByTimeAsync(0)
    h.streams[0].event(1, "e1")
    h.streams[0].end(complete)
    expect(h.current().connection).toBe("ended")
    expect(h.current().overview?.state).toBe("answered")
    expect(h.streams[0].closed).toBe(true)
    h.overview.mockResolvedValue(view(terminal, complete))
    await vi.advanceTimersByTimeAsync(3000)
    expect(h.current().overview?.state).toBe(terminal)
    await vi.advanceTimersByTimeAsync(9000)
    expect(h.overview).toHaveBeenCalledTimes(2)
    h.stop()
  })

  it("does not claim completeness on count mismatch and preserves partial ending", async () => {
    const h = harness()
    h.streams[0].event(1)
    h.streams[0].end({ state: "complete", events: 2 })
    expect(h.current().connection).toBe("reconnecting")
    await vi.advanceTimersByTimeAsync(500)
    h.streams[1].end({ state: "incomplete", events: 1, problem: "cut short" })
    expect(h.current().end?.state).toBe("incomplete")
    expect(h.current().connection).toBe("ended")
    h.stop()
  })

  it("rejects events for a different Evaluation and never displays them", () => {
    const h = harness()
    h.streams[0].event(1, "e2")
    expect(h.current().connection).toBe("error")
    expect(h.current().taken.events).toEqual([])
    h.stop()
  })

  it("distinguishes a nonexistent or unreadable record from a temporary network loss", async () => {
    const h = harness(view("failed", { state: "unreadable", events: 0, problem: "read failed" }))
    await vi.advanceTimersByTimeAsync(0)
    expect(h.current().streamError).toBe("read failed")
    expect(h.current().connection).toBe("error")
    h.stop()
    const failure = harness()
    failure.overview.mockRejectedValue(new ApiError(404, "not found"))
    await vi.advanceTimersByTimeAsync(3000)
    expect(failure.current().overviewError).toBe("not found")
    expect(failure.current().connection).toBe("error")
    failure.stop()
  })

  it("aborts old overview and drops delayed callbacks when the route changes", async () => {
    let resolve!: (value: EvaluationView) => void
    let signal!: AbortSignal
    const changes: WatchState[] = []
    const stream = new FakeStream("old")
    const stop = watchEvaluation("e1", (state) => changes.push(state), {
      overview: (_id, s) => { signal = s; return new Promise((r) => { resolve = r }) },
      stream: () => stream,
    })
    stop()
    expect(signal.aborted).toBe(true)
    expect(stream.closed).toBe(true)
    const before = changes.length
    resolve(view("scored"))
    stream.event(1)
    stream.end({ state: "complete", events: 1 })
    await vi.advanceTimersByTimeAsync(0)
    expect(changes).toHaveLength(before)
  })
})
