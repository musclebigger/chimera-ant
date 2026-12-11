import { describe, expect, it } from "vitest"

import type { HarnessSpec, Spec } from "@/api/types"
import {
  addHarness,
  changeKind,
  emptySpec,
  freeName,
  normalizeSpec,
  removeHarness,
  renameHarness,
  renameProblem,
  setWarehouse,
} from "@/features/assemblies/spec"

const harness = (delegateTo?: string[]): HarnessSpec => ({
  kind: "pi",
  credential: "c",
  model: "m",
  policy: delegateTo ? { delegate_to: delegateTo } : {},
})

const team = (): Spec => ({
  workspace: "/w",
  harnesses: { boss: harness(["a", "b"]), a: harness(), b: harness(["a"]) },
})

describe("spec edits", () => {
  it("sets a warehouse and drops it when cleared", () => {
    const owner = setWarehouse(harness(), "notes")
    expect(owner.warehouse).toBe("notes")
    expect("warehouse" in setWarehouse(owner, "")).toBe(false)
  })

  it("fills in what the API omits", () => {
    const spec = normalizeSpec({ workspace: "", harnesses: null } as unknown as Spec)
    expect(spec.harnesses).toEqual({})
    const withPolicy = normalizeSpec({ workspace: "", harnesses: { x: { kind: "", credential: "", model: "" } } } as unknown as Spec)
    expect(withPolicy.harnesses.x.policy).toEqual({})
  })

  it("adds instances under free names", () => {
    const spec = addHarness(addHarness(emptySpec()))
    expect(Object.keys(spec.harnesses)).toEqual(["agent-1", "agent-2"])
    expect(freeName(spec)).toBe("agent-3")
  })

  it("renames in place and follows references", () => {
    const spec = renameHarness(team(), "a", "worker")
    expect(Object.keys(spec.harnesses)).toEqual(["boss", "worker", "b"])
    expect(spec.harnesses.boss.policy.delegate_to).toEqual(["worker", "b"])
    expect(spec.harnesses.b.policy.delegate_to).toEqual(["worker"])
  })

  it("refuses empty and taken names", () => {
    expect(renameProblem(team(), "a", " ")).toBeDefined()
    expect(renameProblem(team(), "a", "b")).toBeDefined()
    expect(renameProblem(team(), "a", "a")).toBeUndefined()
    expect(renameProblem(team(), "a", "c")).toBeUndefined()
  })

  it("removes an instance and the references to it", () => {
    const spec = removeHarness(team(), "a")
    expect(Object.keys(spec.harnesses)).toEqual(["boss", "b"])
    expect(spec.harnesses.boss.policy.delegate_to).toEqual(["b"])
    expect(spec.harnesses.b.policy.delegate_to).toEqual([])
  })

  it("drops options the new kind does not take", () => {
    const codex = { ...harness(), kind: "codex", options: { sandbox: "read-only", wire_api: "chat" } }
    const kinds = { pi: { options: ["api"] }, codex: { options: ["sandbox", "wire_api"] } }
    expect(changeKind(codex, "pi", kinds).options).toEqual({})
    expect(changeKind(codex, "codex", kinds).options).toEqual(codex.options)
  })
})
