import type { HarnessSpec, Kind, Spec } from "@/api/types"

// Pure edits of an assembly spec. Instances are keyed by name, and other
// instances refer to them by name in policy.delegate_to, so renaming or
// removing one keeps those references in step.

export const emptySpec = (): Spec => ({ workspace: "", harnesses: {} })

/** Fills in what the API may omit, so the form can rely on it. */
export function normalizeSpec(spec: Spec): Spec {
  const harnesses: Record<string, HarnessSpec> = {}
  for (const [name, harness] of Object.entries(spec.harnesses ?? {})) {
    harnesses[name] = { ...harness, policy: harness.policy ?? {} }
  }
  return { ...spec, harnesses }
}

/** The first free name of the form agent-N. */
export function freeName(spec: Spec): string {
  for (let n = 1; ; n++) {
    const name = `agent-${n}`
    if (!(name in spec.harnesses)) return name
  }
}

export function addHarness(spec: Spec): Spec {
  const harness: HarnessSpec = { kind: "", credential: "", model: "", policy: {} }
  return { ...spec, harnesses: { ...spec.harnesses, [freeName(spec)]: harness } }
}

export function updateHarness(spec: Spec, name: string, harness: HarnessSpec): Spec {
  return { ...spec, harnesses: { ...spec.harnesses, [name]: harness } }
}

/** Why `to` cannot replace `from` as an instance name, if it cannot. */
export function renameProblem(spec: Spec, from: string, to: string): string | undefined {
  if (to.trim() === "") return "名称不能为空"
  if (to !== from && to in spec.harnesses) return `已有名为 ${to} 的实例`
  return undefined
}

/** Renames an instance in place, keeping its position and the references to it. */
export function renameHarness(spec: Spec, from: string, to: string): Spec {
  const harnesses: Record<string, HarnessSpec> = {}
  for (const [name, harness] of Object.entries(spec.harnesses)) {
    harnesses[name === from ? to : name] = withDelegates(harness, (d) => d.map((n) => (n === from ? to : n)))
  }
  return { ...spec, harnesses }
}

/** Removes an instance and every reference to it. */
export function removeHarness(spec: Spec, removed: string): Spec {
  const harnesses: Record<string, HarnessSpec> = {}
  for (const [name, harness] of Object.entries(spec.harnesses)) {
    if (name !== removed) harnesses[name] = withDelegates(harness, (d) => d.filter((n) => n !== removed))
  }
  return { ...spec, harnesses }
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

function withDelegates(harness: HarnessSpec, edit: (delegates: string[]) => string[]): HarnessSpec {
  const delegates = harness.policy.delegate_to
  return delegates ? { ...harness, policy: { ...harness.policy, delegate_to: edit(delegates) } } : harness
}
