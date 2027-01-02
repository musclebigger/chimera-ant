import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { ApiError } from "@/api/client"
import { streamRefusal, type EvaluationView, type RecordView } from "./api"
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
  const refusal = vi.fn<typeof streamRefusal>(async () => undefined)
  const stop = watchEvaluation("e1", (state) => changes.push(state), {
    overview, refusal, stream: (url) => { const s = new FakeStream(url); streams.push(s); return s },
  })
  return {
    streams, changes, overview, refusal, stop,
    current: () => changes[changes.length - 1],
    latest: () => streams[streams.length - 1],
  }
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
      refusal: async () => undefined,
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

  it("resumes a quiet stream however often and long the network breaks, at most 8 s apart", async () => {
    const h = harness()
    h.streams[0].event(1)
    const waits: number[] = []
    for (let i = 0; i < 20; i++) {
      h.latest().onopen?.(new Event("open"))
      h.latest().onerror?.(new Event("error"))
      expect(h.current().connection).toBe("reconnecting")
      const before = h.streams.length
      let waited = 0
      while (h.streams.length === before) {
        await vi.advanceTimersByTimeAsync(500)
        waited += 500
      }
      waits.push(waited)
      expect(h.latest().url).toContain("?after=1")
    }
    expect(waits.slice(0, 6)).toEqual([500, 1000, 2000, 4000, 8000, 8000])
    expect(Math.max(...waits)).toBe(8000)
    // A new event, and only that, begins the waits anew.
    h.latest().event(2)
    h.latest().onerror?.(new Event("error"))
    const before = h.streams.length
    await vi.advanceTimersByTimeAsync(500)
    expect(h.streams).toHaveLength(before + 1)
    expect(h.latest().url).toContain("?after=2")
    h.stop()
  })

  it("keeps the last overview through an outage, and on recovery resumes at once and fills in the end", async () => {
    const h = harness()
    await vi.advanceTimersByTimeAsync(0)
    h.streams[0].event(1)
    h.streams[0].event(2)
    h.overview.mockRejectedValue(new TypeError("Failed to fetch"))
    h.latest().onerror?.(new Event("error"))
    const until = Date.now() + 40_000
    while (Date.now() < until) {
      await vi.advanceTimersByTimeAsync(500)
      if (!h.latest().closed) h.latest().onerror?.(new Event("error"))
    }
    expect(h.current()).toMatchObject({ connection: "reconnecting", overviewError: "Failed to fetch", overview: { state: "running" } })
    expect(h.current().taken.events).toHaveLength(2)

    // Just broken again, its next retry is 8 s away: the overview's recovery comes first.
    await vi.advanceTimersToNextTimerAsync()
    while (h.latest().closed) await vi.advanceTimersByTimeAsync(100)
    h.latest().onerror?.(new Event("error"))
    const complete = { state: "complete", events: 4 } as const
    h.overview.mockResolvedValue(view("scored", complete))
    const before = h.streams.length
    await vi.advanceTimersByTimeAsync(3000)
    expect(h.streams).toHaveLength(before + 1)
    expect(h.current().overviewError).toBeUndefined()
    expect(h.current().overview?.state).toBe("scored")
    expect(h.latest().url).toContain("?after=2")
    for (const seq of [2, 3, 4]) h.latest().event(seq)
    h.latest().end(complete)
    expect(h.current().taken.events.map((e) => e.seq)).toEqual([1, 2, 3, 4])
    expect(h.current().connection).toBe("ended")
    await vi.advanceTimersByTimeAsync(3000)
    expect(vi.getTimerCount()).toBe(0)
    h.stop()
  })

  it.each([
    ["a gap", (s: FakeStream) => s.event(3)],
    ["a count that does not match", (s: FakeStream) => s.end({ state: "complete", events: 2 })],
    ["an incomplete record said to hold more than came", (s: FakeStream) => s.end({ state: "incomplete", events: 2 })],
  ])("gives up on %s after 5 retries, though every stream opens and the network breaks between", async (_name, damage) => {
    const h = harness()
    h.latest().event(1)
    for (let i = 0; i < 5; i++) {
      h.latest().onopen?.(new Event("open"))
      damage(h.latest())
      expect(h.current().connection).toBe("reconnecting")
      await vi.advanceTimersByTimeAsync(8000)
      h.latest().onerror?.(new Event("error"))
      await vi.advanceTimersByTimeAsync(8000)
    }
    h.latest().onopen?.(new Event("open"))
    damage(h.latest())
    expect(h.current().connection).toBe("error")
    expect(h.current().streamError).toContain("连续重试失败")
    const streams = h.streams.length
    await vi.advanceTimersByTimeAsync(60_000)
    expect(h.streams).toHaveLength(streams)
    h.stop()
  })

  it("counts a record's damage anew once a new event came", async () => {
    const h = harness()
    for (let seq = 1; seq <= 8; seq++) {
      h.latest().event(seq)
      h.latest().event(seq + 2)
      expect(h.current().connection).toBe("reconnecting")
      await vi.advanceTimersByTimeAsync(500)
      expect(h.latest().url).toContain("?after=" + seq)
    }
    h.stop()
  })

  it("stops at once when the service refuses the stream, and not when a proxy fails", async () => {
    const h = harness()
    h.latest().event(1)
    h.latest().readyState = 2
    h.latest().onerror?.(new Event("error"))
    await vi.advanceTimersByTimeAsync(500)
    expect(h.streams).toHaveLength(2)
    h.refusal.mockResolvedValue("the cursor 1 is past the 0 events there are")
    h.latest().readyState = 2
    h.latest().onerror?.(new Event("error"))
    await vi.advanceTimersByTimeAsync(60_000)
    expect(h.refusal).toHaveBeenLastCalledWith("/api/evaluations/e1/events?after=1", expect.any(AbortSignal))
    expect(h.current()).toMatchObject({ connection: "error", streamError: "the cursor 1 is past the 0 events there are" })
    expect(h.streams).toHaveLength(2)
    h.stop()
  })

  it("learns that the record became unreadable while the stream is resumed, the board being done", async () => {
    const h = harness(view("scored", { state: "complete", events: 2 }))
    await vi.advanceTimersByTimeAsync(0)
    h.latest().event(1)
    h.latest().onerror?.(new Event("error"))
    h.overview.mockResolvedValue(view("scored", { state: "unreadable", events: 0, problem: "read failed" }))
    await vi.advanceTimersByTimeAsync(3000)
    expect(h.current()).toMatchObject({ connection: "error", streamError: "read failed" })
    expect(vi.getTimerCount()).toBe(0)
    h.stop()
  })

  it("resumes a stream that seems open when the overview recovers, as behind a proxy whose service was gone", async () => {
    const h = harness()
    await vi.advanceTimersByTimeAsync(0)
    h.latest().onopen?.(new Event("open"))
    h.latest().event(1)
    h.overview.mockRejectedValueOnce(new ApiError(500, "proxy"))
    await vi.advanceTimersByTimeAsync(3000)
    expect(h.current()).toMatchObject({ connection: "connected", overviewError: "proxy" })
    await vi.advanceTimersByTimeAsync(3000)
    expect(h.streams).toHaveLength(2)
    expect(h.streams[0].closed).toBe(true)
    expect(h.latest().url).toContain("?after=1")
    expect(h.current().connection).toBe("reconnecting")
    h.stop()
  })

  it.each([
    ["the record's end", { state: "incomplete", events: 1 }],
    ["events", { state: "live", events: 3 }],
  ] as const)("resumes an open stream that does not bring %s the service has, the overview never failing", async (_name, record) => {
    const h = harness()
    await vi.advanceTimersByTimeAsync(0)
    h.latest().event(1)
    h.overview.mockResolvedValue(view("running", record))
    await vi.advanceTimersByTimeAsync(3000)
    expect(h.streams).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(3500)
    expect(h.streams).toHaveLength(2)
    expect(h.latest().url).toContain("?after=1")
    h.stop()
  })

  it("leaves a stream alone that is quiet with nothing more to bring, or slow but bringing it", async () => {
    const quiet = harness(view("running", { state: "live", events: 1 }))
    quiet.latest().event(1)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(quiet.streams).toHaveLength(1)
    quiet.stop()
    const slow = harness(view("scored", { state: "complete", events: 100 }))
    for (let seq = 1; seq <= 20; seq++) {
      slow.latest().event(seq)
      await vi.advanceTimersByTimeAsync(2900)
    }
    expect(slow.streams).toHaveLength(1)
    slow.stop()
  })

  it("does not cut short a damaged record's wait when the overview recovers", async () => {
    const h = harness()
    await vi.advanceTimersByTimeAsync(0)
    for (const wait of [500, 1000, 2000, 4000]) {
      h.latest().event(2)
      await vi.advanceTimersByTimeAsync(wait)
    }
    expect(h.streams).toHaveLength(5)
    h.overview.mockRejectedValueOnce(new TypeError("Failed to fetch"))
    h.latest().event(2) // the next retry is 8 s away
    await vi.advanceTimersByTimeAsync(7900)
    expect(h.current().overviewError).toBeUndefined()
    expect(h.streams).toHaveLength(5)
    await vi.advanceTimersByTimeAsync(100)
    expect(h.streams).toHaveLength(6)
    h.stop()
  })

  it("does not count anew for an event already taken", async () => {
    const h = harness()
    h.latest().event(1)
    for (const wait of [500, 1000, 2000, 4000, 8000]) {
      h.latest().event(1)
      h.latest().event(3)
      expect(h.current().connection).toBe("reconnecting")
      await vi.advanceTimersByTimeAsync(wait)
    }
    h.latest().event(1)
    h.latest().event(3)
    expect(h.current().connection).toBe("error")
    h.stop()
  })

  it("asks why only for a stream closed for good, and drops an answer that comes after it was resumed", async () => {
    const h = harness()
    h.latest().onerror?.(new Event("error"))
    expect(h.refusal).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(500)
    let answer!: (reason: string) => void
    h.refusal.mockImplementation(() => new Promise((resolve) => { answer = resolve }))
    h.latest().readyState = 2
    h.latest().onerror?.(new Event("error"))
    await vi.advanceTimersByTimeAsync(1000)
    expect(h.streams).toHaveLength(3)
    answer("too late")
    await vi.advanceTimersByTimeAsync(0)
    expect(h.current().connection).toBe("reconnecting")
    h.latest().event(1)
    expect(h.current()).toMatchObject({ connection: "connected", taken: { events: [{ seq: 1 }] } })
    h.stop()
  })

  it("leaves nothing behind when left while it waits to resume", async () => {
    const h = harness()
    await vi.advanceTimersByTimeAsync(0)
    let answer!: (reason: string) => void
    h.refusal.mockImplementation(() => new Promise((resolve) => { answer = resolve }))
    h.latest().readyState = 2
    h.latest().onerror?.(new Event("error"))
    h.stop()
    expect(h.refusal.mock.calls[0][1].aborted).toBe(true)
    expect(vi.getTimerCount()).toBe(0)
    const changes = h.changes.length
    answer("too late")
    await vi.advanceTimersByTimeAsync(60_000)
    expect(h.changes).toHaveLength(changes)
    expect(h.streams).toHaveLength(1)
  })
})

describe("streamRefusal", () => {
  afterEach(() => vi.unstubAllGlobals())
  const answering = (answer: () => Promise<Response>) => {
    const fetched = vi.fn<(url: string, init: RequestInit) => Promise<Response>>(answer)
    vi.stubGlobal("fetch", fetched)
    return fetched
  }

  it.each([400, 404])("gives the service's reason for %i", async (status) => {
    answering(async () => new Response(JSON.stringify({ error: "refused" }), { status }))
    expect(await streamRefusal("/events", new AbortController().signal)).toBe("refused")
  })

  it("takes a stream, a failing server and a broken network for no refusal, and lets the stream go", async () => {
    const fetched = answering(async () => new Response("data: {}", { status: 200 }))
    expect(await streamRefusal("/events", new AbortController().signal)).toBeUndefined()
    expect(fetched.mock.calls[0][1].signal?.aborted).toBe(true)
    answering(async () => new Response("", { status: 502 }))
    expect(await streamRefusal("/events", new AbortController().signal)).toBeUndefined()
    answering(async () => { throw new TypeError("Failed to fetch") })
    expect(await streamRefusal("/events", new AbortController().signal)).toBeUndefined()
  })
})
