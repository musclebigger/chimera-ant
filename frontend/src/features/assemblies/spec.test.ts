import { describe, expect, it } from "vitest"

import type { HarnessSpec, Spec } from "@/api/types"
import {
  addHarness,
  agentSetup,
  changeKind,
  freeName,
  newSpec,
  normalizeSpec,
  removeHarness,
  renameHarness,
  renameProblem,
  setDescription,
  setWarehouse,
} from "@/features/assemblies/spec"

const harness = (): HarnessSpec => ({ kind: "pi", credential: "c", model: "m", policy: {} })

const team = (): Spec => ({
  collaboration: { type: "custom", entry: "boss", links: { boss: ["a", "b"], b: ["a"] } },
  harnesses: { boss: harness(), a: harness(), b: harness() },
})

describe("spec edits", () => {
  it("sets a warehouse and drops it when cleared", () => {
    const owner = setWarehouse(harness(), "notes")
    expect(owner.warehouse).toBe("notes")
    expect("warehouse" in setWarehouse(owner, "")).toBe(false)
  })

  it("sets a description and drops it when cleared", () => {
    const described = setDescription(harness(), "writes drafts")
    expect(described.description).toBe("writes drafts")
    expect("description" in setDescription(described, "")).toBe(false)
  })

  it("fills in what the API omits", () => {
    const spec = normalizeSpec({ harnesses: null } as unknown as Spec)
    expect(spec.harnesses).toEqual({})
    expect(spec.collaboration).toEqual({ type: "" })
    const withPolicy = normalizeSpec({ harnesses: { x: { kind: "", credential: "", model: "" } } } as unknown as Spec)
    expect(withPolicy.harnesses.x.policy).toEqual({})
  })

  it("starts a spec of a collaboration type", () => {
    const spec = newSpec("supervisor", ["lead", "w"])
    expect(Object.keys(spec.harnesses)).toEqual(["lead", "w"])
    expect(spec.collaboration).toEqual({ type: "supervisor", entry: "lead" })
  })

  it("adds instances under free names, fitting them into the collaboration", () => {
    const spec = addHarness(addHarness(newSpec("hierarchy", ["lead"])))
    expect(Object.keys(spec.harnesses)).toEqual(["lead", "agent-1", "agent-2"])
    expect(freeName(spec)).toBe("agent-3")
    expect(spec.collaboration.parents).toEqual({ "agent-1": "lead", "agent-2": "lead" })
  })

  it("renames in place and follows references", () => {
    const spec = renameHarness(team(), "a", "worker")
    expect(Object.keys(spec.harnesses)).toEqual(["boss", "worker", "b"])
    expect(spec.collaboration.links).toEqual({ boss: ["worker", "b"], b: ["worker"] })
  })

  it("refuses empty and taken names", () => {
    expect(renameProblem(team(), "a", " ")).toBeDefined()
    expect(renameProblem(team(), "a", "b")).toBeDefined()
    expect(renameProblem(team(), "a", "a")).toBeUndefined()
    expect(renameProblem(team(), "a", "c")).toBeUndefined()
    expect(renameProblem(team(), "a", 'say "hi"')).toBeDefined()
  })

  it("removes an instance and the references to it", () => {
    const spec = removeHarness(team(), "a")
    expect(Object.keys(spec.harnesses)).toEqual(["boss", "b"])
    expect(spec.collaboration.links).toEqual({ boss: ["b"], b: [] })
  })

  it("drops options the new kind does not take", () => {
    const codex = { ...harness(), kind: "codex", options: { sandbox: "read-only", wire_api: "chat" } }
    const kinds = { pi: { options: ["api"] }, codex: { options: ["sandbox", "wire_api"] } }
    expect(changeKind(codex, "pi", kinds).options).toEqual({})
    expect(changeKind(codex, "codex", kinds).options).toEqual(codex.options)
  })

  it("names and drops the whole agent setup for a kind its space provides, keeping the description", () => {
    const agent: HarnessSpec = {
      ...harness(),
      options: { api: "x" },
      description: "starts the work",
      prompt: ["p"],
      warehouse: "notes",
      policy: { files: [{ path: ".", access: "read" }] },
    }
    const kinds = { pi: { options: ["api"] }, "knowledge-runner": { options: [], space: true } }
    expect(agentSetup(agent)).toEqual(["凭证", "模型", "选项", "提示词", "权限", "数仓"])
    const provided = changeKind(agent, "knowledge-runner", kinds)
    expect(provided).toEqual({
      kind: "knowledge-runner",
      credential: "",
      model: "",
      description: "starts the work",
      policy: {},
    })
    expect(agentSetup(provided)).toEqual([])
    expect(agentSetup(newSpec("solo", ["a"]).harnesses.a)).toEqual([])
  })
})
