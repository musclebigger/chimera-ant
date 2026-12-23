import { describe, expect, it } from "vitest"

import type { RunEvent } from "@/api/types"
import { proposedOps, transcript } from "@/features/kcp/transcript"

const at = "2026-12-23T00:00:00Z"
const e = (task: string, kind: string, data?: unknown): RunEvent => ({
  task,
  kind,
  data: data === undefined ? undefined : typeof data === "string" ? data : JSON.stringify(data),
  time: at,
})

const proposal = {
  type: "verification",
  target: { kind: "node", id: "N-03" },
  ops: [{ verb: "verify node", op: { Node: "N-03", Verification: "refuted" } }],
  reason: "按金额 BE 最高",
  evidence: ["EV-2"],
}

describe("transcript", () => {
  it("reads each question, what was said and the tools called, in order, and how it ended", () => {
    const turns = transcript([
      e("q1", "question", "N-03 成立吗？"),
      e("q1", "state.running"),
      e("q1", "tool", { id: "t1", name: "mcp__kcp__kcp_object", input: { kind: "node", id: "N-03" } }),
      e("q1", "tool.result", { id: "t1", name: "mcp__kcp__kcp_object", output: "{}" }),
      e("q1", "text", "被 EV-2 反驳。"),
      e("q1", "state.succeeded"),
      e("q2", "question", "那改吗？"),
      e("q2", "state.running"),
    ])
    expect(turns).toEqual([
      {
        id: "q1",
        question: "N-03 成立吗？",
        state: "succeeded",
        steps: [
          { kind: "tool", id: "t1", name: "kcp_object", input: { kind: "node", id: "N-03" }, error: undefined, done: true },
          { kind: "text", text: "被 EV-2 反驳。" },
        ],
      },
      { id: "q2", question: "那改吗？", state: "running", steps: [] },
    ])
  })

  it("makes a proposal the tool took in a proposal, and leaves one it refused a failed call", () => {
    const [turn] = transcript([
      e("q1", "question", "改吧"),
      e("q1", "tool", { id: "p1", name: "mcp__kcp__kcp_propose_correction", input: proposal }),
      e("q1", "tool.result", { id: "p1", name: "mcp__kcp__kcp_propose_correction", output: "{}" }),
      e("q1", "tool", { id: "p2", name: "mcp__kcp__kcp_propose_correction", input: { type: "approval" } }),
      e("q1", "tool.result", { id: "p2", name: "mcp__kcp__kcp_propose_correction", output: "没有这种纠正", error: true }),
      e("q1", "state.failed", "model unavailable"),
    ])
    expect(turn.steps[0]).toEqual({ kind: "proposal", id: "p1", proposal })
    expect(turn.steps[1]).toMatchObject({ kind: "tool", name: "kcp_propose_correction", error: true, done: true })
    expect(turn.state).toBe("failed")
    expect(turn.error).toBe("model unavailable")
  })

  it("gives a proposal's operations as the correction dialog takes them", () => {
    expect(proposedOps(proposal as Parameters<typeof proposedOps>[0])).toEqual([{ Verb: "verify node", Op: { Node: "N-03", Verification: "refuted" } }])
  })
})
