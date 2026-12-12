import { describe, expect, it } from "vitest"

import { diffRows } from "@/features/test-runs/diff"

const numbered = (n: number) => Array.from({ length: n }, (_, i) => `line ${i + 1}`).join("\n") + "\n"

describe("diffRows", () => {
  it("shows an added file as added lines", () => {
    expect(diffRows(undefined, "a\nb\n")).toEqual([
      { kind: "added", text: "a" },
      { kind: "added", text: "b" },
    ])
  })

  it("shows a deleted file as removed lines", () => {
    expect(diffRows("a\n", undefined)).toEqual([{ kind: "removed", text: "a" }])
  })

  it("folds long unchanged runs, keeping context around changes", () => {
    const before = numbered(20)
    const after = before.replace("line 10\n", "line ten\n")
    const rows = diffRows(before, after, 2)
    expect(rows).toEqual([
      { kind: "folded", count: 7 },
      { kind: "same", text: "line 8" },
      { kind: "same", text: "line 9" },
      { kind: "removed", text: "line 10" },
      { kind: "added", text: "line ten" },
      { kind: "same", text: "line 11" },
      { kind: "same", text: "line 12" },
      { kind: "folded", count: 8 },
    ])
  })

  it("keeps short unchanged runs whole", () => {
    const rows = diffRows("a\nb\nc\n", "a\nB\nc\n", 3)
    expect(rows.every((row) => row.kind !== "folded")).toBe(true)
    expect(rows).toHaveLength(4)
  })
})
