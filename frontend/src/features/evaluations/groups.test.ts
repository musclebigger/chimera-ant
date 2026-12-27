import { describe, expect, it } from "vitest"
import { groupEvents } from "./groups"
import type { TraceEvent } from "./record"

const event = (seq: number, fields: Partial<TraceEvent> = {}): TraceEvent => ({ seq, kind: "text", time: "", ...fields })
const fact = (seq: number, kind: string, data: object) => event(seq, {
  space: "task-agents", kind: "taskagents." + kind, data: JSON.stringify(data),
})
describe("groupEvents", () => {
  it("keeps real space, collaboration, round and instance identities separate", () => {
    const events = [
      event(1, { space: "workers", collaboration: "c", round: "r", agent: "a", kind: "state.running" }),
      event(2, { space: "semantic", collaboration: "c", round: "r", agent: "a" }),
      event(3, { space: "workers", collaboration: "other", round: "r", agent: "a" }),
      event(4, { space: "workers", collaboration: "c", round: "r", agent: "b" }),
      event(5, { space: "workers", collaboration: "c", round: "r", agent: "a", kind: "state.failed" }),
      event(6, { space: "workers", collaboration: "c", kind: "a2a.status" }),
      event(7, { agent: "historical" }),
      event(8, { kind: "answer.ended" }),
    ]
    const groups = groupEvents(events)
    expect(groups.spaces.map((s) => s.id)).toEqual(["workers", "semantic", ""])
    const worker = groups.spaces[0].collaborations
    expect(worker.map((c) => c.id)).toEqual(["c", "other"])
    expect(worker[0].rounds.map((r) => [r.agent, r.events.map((e) => e.seq)])).toEqual([["a", [1, 5]], ["b", [4]]])
    expect(worker[0].rounds[0].state).toBe("failed")
    expect(worker[0].events.map((e) => e.seq)).toEqual([6])
    expect(groups.spaces[2].collaborations[0].id).toBe("")
    expect(groups.spaces[2].collaborations[0].rounds[0].id).toBe("")
    expect(groups.answer.map((e) => e.seq)).toEqual([8])
  })

  it("preserves actual task facts, stages and source collaboration IDs", () => {
    const groups = groupEvents([
      fact(1, "decided", { round: 1, collaboration: "decide" }),
      fact(2, "dispatched", { round: 1, task: "t" }),
      fact(3, "reported", { round: 1, task: "t", worker: "w", collaboration: "worker-run" }),
      fact(4, "returned", { round: 1, task: "t", detail: "invalid" }),
      fact(5, "reported", { round: 1, task: "t", worker: "w", collaboration: "worker-retry" }),
      fact(6, "accepted", { round: 1, task: "t", collaboration: "review" }),
      fact(7, "built", { round: 2, detail: "v1" }),
      event(8, { space: "task-agents", kind: "taskagents.reported", data: "invalid" }),
    ])
    const s = groups.spaces[0]
    expect(s.stages.map((f) => f.event.seq)).toEqual([1, 7])
    expect(s.tasks[0].facts.map((f) => f.event.seq)).toEqual([2, 3, 4, 5, 6])
    expect(s.tasks[0].facts.map((f) => f.collaboration)).toEqual([undefined, "worker-run", undefined, "worker-retry", "review"])
    expect(s.collaborations[0].events.map((e) => e.seq)).toEqual([8])
  })
})
