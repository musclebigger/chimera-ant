import type { CollaborationType, HarnessSpec, Kind, Spec } from "@/api/types"
import { instanceAdded, instanceRemoved, instanceRenamed, structure } from "@/features/assemblies/collaboration"

// Pure edits of an assembly spec. Instances are keyed by name, and the
// collaboration refers to them by name, so adding, renaming or removing one
// keeps the collaboration in step.

const newHarness = (): HarnessSpec => ({ kind: "", credential: "", model: "", policy: {} })

/** A spec of the given collaboration type, with an unconfigured instance per name, the first being the entry. */
export function newSpec(workspace: string, type: CollaborationType, names: string[]): Spec {
  return {
    workspace,
    collaboration: structure(type, names),
    harnesses: Object.fromEntries(names.map((name) => [name, newHarness()])),
  }
}

/** Fills in what the API may omit, so the form can rely on it. */
export function normalizeSpec(spec: Spec): Spec {
  const harnesses: Record<string, HarnessSpec> = {}
  for (const [name, harness] of Object.entries(spec.harnesses ?? {})) {
    harnesses[name] = { ...harness, policy: harness.policy ?? {} }
  }
  return { ...spec, collaboration: spec.collaboration ?? { type: "" }, harnesses }
}

/** The first free name of the form agent-N. */
export function freeName(spec: Spec): string {
  for (let n = 1; ; n++) {
    const name = `agent-${n}`
    if (!(name in spec.harnesses)) return name
  }
}

export function addHarness(spec: Spec): Spec {
  const name = freeName(spec)
  return {
    ...spec,
    collaboration: instanceAdded(spec.collaboration, name),
    harnesses: { ...spec.harnesses, [name]: newHarness() },
  }
}

export function updateHarness(spec: Spec, name: string, harness: HarnessSpec): Spec {
  return { ...spec, harnesses: { ...spec.harnesses, [name]: harness } }
}

/** Why `to` cannot replace `from` as an instance name, if it cannot. */
export function renameProblem(spec: Spec, from: string, to: string): string | undefined {
  if (to.trim() === "") return "名称不能为空"
  if (/["<>]/.test(to)) return "名称不能包含 \"、< 或 >：agent 之间用名字互相称呼"
  if (to !== from && to in spec.harnesses) return `已有名为 ${to} 的实例`
  return undefined
}

/** Renames an instance in place, keeping its position and the references to it. */
export function renameHarness(spec: Spec, from: string, to: string): Spec {
  const harnesses = Object.fromEntries(Object.entries(spec.harnesses).map(([name, h]) => [name === from ? to : name, h]))
  return { ...spec, collaboration: instanceRenamed(spec.collaboration, from, to), harnesses }
}

/** Removes an instance and every reference to it. */
export function removeHarness(spec: Spec, removed: string): Spec {
  const harnesses = Object.fromEntries(Object.entries(spec.harnesses).filter(([name]) => name !== removed))
  return { ...spec, collaboration: instanceRemoved(spec.collaboration, removed), harnesses }
}

/** Switches an instance to another kind, dropping the options it does not take. */
export function changeKind(harness: HarnessSpec, kind: string, kinds: Record<string, Kind>): HarnessSpec {
  const allowed = kinds[kind]?.options ?? []
  const options = Object.fromEntries(Object.entries(harness.options ?? {}).filter(([key]) => allowed.includes(key)))
  return { ...harness, kind, options }
}

/** Gives an instance its own warehouse, or takes it away for an empty name. */
export function setWarehouse(harness: HarnessSpec, warehouse: string): HarnessSpec {
  const next = { ...harness }
  if (warehouse) next.warehouse = warehouse
  else delete next.warehouse
  return next
}

/** Describes an instance to the others, or drops the description when it is empty. */
export function setDescription(harness: HarnessSpec, description: string): HarnessSpec {
  const next = { ...harness }
  if (description) next.description = description
  else delete next.description
  return next
}
