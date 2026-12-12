import { describe, expect, it } from "vitest"

import { parseToolCall, parseToolResult, toolSummary } from "@/features/test-runs/tool-events"

describe("tool events", () => {
  it("parses calls and results, and nothing else", () => {
    expect(parseToolCall('{"id":"1","name":"bash","input":{"command":"ls"}}')).toEqual({
      id: "1",
      name: "bash",
      input: { command: "ls" },
    })
    expect(parseToolResult('{"id":"1","name":"bash","output":"a","truncated":3}')?.truncated).toBe(3)
    expect(parseToolCall("not json")).toBeUndefined()
    expect(parseToolCall(undefined)).toBeUndefined()
  })

  it("sums a call up by its command or path, else by its input", () => {
    expect(toolSummary({ id: "1", name: "bash", input: { command: "cat probe.txt" } })).toBe("cat probe.txt")
    expect(toolSummary({ id: "2", name: "write", input: { path: "a.md", content: "x" } })).toBe("a.md")
    expect(toolSummary({ id: "3", name: "Read", input: { file_path: "b.txt" } })).toBe("b.txt")
    expect(toolSummary({ id: "4", name: "grep", input: { pattern: "x" } })).toBe('{"pattern":"x"}')
    expect(toolSummary({ id: "5", name: "noop" })).toBe("")
  })
})
