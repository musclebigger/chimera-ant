import { describe, expect, it } from "vitest"

import { evaluationLabel, evaluationOver, lastTaken, nothingTaken, recordLabel, take, type TraceEvent } from "./record"

const ev = (seq: number, evaluation: string | undefined = "e1"): TraceEvent => ({ seq, evaluation, kind: "text", time: "" })

describe("take", () => {
  it("takes events in their places, dropping those taken again", () => {
    let t = nothingTaken
    for (const seq of [1, 2, 2, 1, 3]) t = take(t, "e1", ev(seq))
    expect(t.events.map((e) => e.seq)).toEqual([1, 2, 3])
    expect(t.gap).toBeUndefined()
    expect(lastTaken(t)).toBe(3)
  })

  it("does not take past a skipped place, and says where to resume from", () => {
    const t = take(take(nothingTaken, "e1", ev(1)), "e1", ev(3))
    expect(t.events.map((e) => e.seq)).toEqual([1])
    expect(t.gap).toBe(3)
    expect(lastTaken(t)).toBe(1)
    // Resumed, the next in place is taken and the gap forgotten.
    const resumed = take(t, "e1", ev(2))
    expect(resumed.events.map((e) => e.seq)).toEqual([1, 2])
    expect(resumed.gap).toBeUndefined()
  })

  it("refuses an event of another Evaluation, and takes one naming none as the record's", () => {
    const t = take(nothingTaken, "e1", ev(1, "e2"))
    expect(t.events).toEqual([])
    expect(t.foreign).toContain("e2")
    const legacy: TraceEvent = { seq: 1, kind: "text", time: "" }
    expect(legacy).not.toHaveProperty("evaluation")
    expect(take(nothingTaken, "e1", legacy).events).toEqual([legacy])
  })
})

describe("labels", () => {
  it("says the Evaluation stands where the board says, scoring still once answered", () => {
    expect(evaluationLabel("answered")).toBe("已回答，判分中")
    expect(evaluationOver("answered")).toBe(false)
    for (const s of ["scored", "unscored", "failed"] as const) expect(evaluationOver(s)).toBe(true)
  })

  it("says of a complete record only that it is complete, and of none whether one is still to come", () => {
    expect(recordLabel("complete", "answered")).toBe("记录完整")
    expect(recordLabel("none", "running")).toBe("等待记录建立")
    expect(recordLabel("none", "failed")).toBe("这次回答没有留下记录")
  })
})
