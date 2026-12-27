import { describe, expect, it } from "vitest"

import { type Board, changing, failureOf, over, refreshEvery, type State, stateOf, submitQuery, type Task } from "./board"

const task = (state: State): Task => ({ dir: ".", name: "dabstep/task-5", task_type: "数据分析", scored: true, state, updated: "" })
const board = (evaluation: boolean, ...states: State[]): Board => ({
  evaluation,
  submissions: [{ id: "s1", seq: 1, name: "dabstep", by: "alice", at: "", tasks: states.map(task) }],
})

describe("stateOf", () => {
  it("names every state the board keeps", () => {
    const states: State[] = ["registered", "handed-over", "running", "answered", "scored", "unscored", "failed"]
    expect(states.map((s) => stateOf(s).label)).toEqual(["已登记", "已转交", "进行中", "已回答", "已判分", "无判分", "失败"])
    expect(stateOf("failed").variant).toBe("destructive")
  })

  it("shows a state it does not know as it is named", () => {
    expect(stateOf("paused" as State)).toEqual({ label: "paused", variant: "outline" })
  })
})

describe("over", () => {
  it("is true of scored, unscored and failed alone", () => {
    expect((["scored", "unscored", "failed"] as State[]).every(over)).toBe(true)
    expect((["registered", "handed-over", "running", "answered"] as State[]).some(over)).toBe(false)
  })
})

describe("changing", () => {
  it("holds while a task is at its Evaluation", () => {
    expect(changing(board(true, "scored", "running"))).toBe(true)
    expect(changing(board(true, "answered"))).toBe(true)
  })

  it("holds for a registered task only while the board hands tasks over", () => {
    expect(changing(board(true, "registered"))).toBe(true)
    expect(changing(board(false, "registered"))).toBe(false)
  })

  it("ends once every task has ended", () => {
    expect(changing(board(true, "scored", "unscored", "failed"))).toBe(false)
    expect(changing({ evaluation: true, submissions: [] })).toBe(false)
  })
})

describe("refreshEvery", () => {
  it("reads the board often while it is to change, seldom else", () => {
    expect(refreshEvery(board(true, "running"))).toBe(3000)
    expect(refreshEvery(board(true, "scored"))).toBe(30000)
  })
})

describe("failureOf", () => {
  it("is a refusal for the board's 4xx alone", () => {
    expect([400, 403, 413, 415].map(failureOf)).toEqual(["refused", "refused", "refused", "refused"])
  })

  it("is unknown for a 5xx, no answer, or an answer that could not be read", () => {
    expect([500, 502, 503, undefined, 201].map(failureOf)).toEqual(["unknown", "unknown", "unknown", "unknown", "unknown"])
  })
})

describe("submitQuery", () => {
  it("says who submits, and the name only if given", () => {
    expect(submitQuery(" alice ", "")).toBe("by=alice")
    expect(submitQuery("alice", " 第 5 题 ")).toBe("by=alice&name=%E7%AC%AC+5+%E9%A2%98")
  })
})
