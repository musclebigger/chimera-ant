import { describe, expect, it } from "vitest"

import type { RunEvent } from "@/api/types"
import { answerState, conversation } from "@/features/test-runs/conversation"

const status = (id: string, state: string, from: string, to: string, text: string, task = "run", topic?: string): RunEvent => ({
  task,
  kind: "a2a.status",
  time: "2026-12-12T00:00:00Z",
  data: JSON.stringify({
    taskId: `run/${to}`,
    contextId: "run",
    status: { state, message: { messageId: id, parts: [{ text }] } },
    metadata: { from, to, topic },
  }),
})

describe("conversation", () => {
  it("reads the messages of the run's collaboration, in order", () => {
    const events: RunEvent[] = [
      { task: "run", kind: "state.running", time: "2026-12-12T00:00:00Z" },
      status("m1", "TASK_STATE_WORKING", "", "lead", "ship it"),
      { task: "run/round", kind: "text", data: "thinking", time: "2026-12-12T00:00:00Z" },
      status("m2", "TASK_STATE_WORKING", "lead", "writer", "draft"),
      status("m3", "TASK_STATE_INPUT_REQUIRED", "writer", "lead", "which tone?"),
      status("m9", "TASK_STATE_COMPLETED", "x", "y", "another run's", "other"),
    ]
    expect(conversation("run", events).map((m) => [m.from, m.to, m.state, m.text])).toEqual([
      ["", "lead", "working", "ship it"],
      ["lead", "writer", "working", "draft"],
      ["writer", "lead", "input-required", "which tone?"],
    ])
  })

  it("reads the topic of a message on a bus", () => {
    const [m] = conversation("run", [status("m1", "TASK_STATE_WORKING", "a", "b", "news", "run", "drafts")])
    expect(m.topic).toBe("drafts")
  })

  it("keeps a message reported again once", () => {
    const again = status("m1", "TASK_STATE_WORKING", "", "lead", "ship it")
    expect(conversation("run", [again, again])).toHaveLength(1)
  })

  it("skips what it cannot read", () => {
    const broken: RunEvent = { task: "run", kind: "a2a.status", data: "{", time: "2026-12-12T00:00:00Z" }
    expect(conversation("run", [broken, status("m1", "TASK_STATE_UNKNOWN", "", "a", "x")])).toEqual([])
  })

  it("tells how the user's task stands", () => {
    const asked = conversation("run", [
      status("m1", "TASK_STATE_WORKING", "", "lead", "merge"),
      status("m2", "TASK_STATE_INPUT_REQUIRED", "lead", "", "which branch?"),
    ])
    expect(answerState(asked)).toBe("input-required")
    expect(answerState(asked.slice(0, 1))).toBeUndefined()
  })
})
