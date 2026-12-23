import type { ChangeRequest, Correction, Kind, LoggedOp, Ref, TraceEvent } from "@/features/kcp/api"
import type { Done } from "@/features/kcp/trace"

/** The field an operation names an object of each kind by, when it takes one. */
const named: Partial<Record<Kind, string>> = {
  node: "Node",
  concept: "Concept",
  index: "Index",
  evidence: "Evidence",
  relation: "Relation",
}

/** The kinds an operation names by its own ID field. */
const byID = new Set<Kind>(["unresolved", "relation_type", "rule"])

/**
 * The blank operation, with the object corrected filled in where the
 * operation names one: as Kind and ID (or Object), as the field of its kind,
 * or as ID for the kinds named so. The rest is the person's to fill.
 */
export function fillTarget(op: LoggedOp, target: Ref): LoggedOp {
  if (typeof op.Op !== "object" || op.Op === null) return op
  const fields = { ...(op.Op as Record<string, unknown>) }
  if ("Kind" in fields && "ID" in fields) {
    fields.Kind = target.Kind
    fields.ID = target.ID
  } else if ("Kind" in fields && "Object" in fields) {
    fields.Kind = target.Kind
    fields.Object = target.ID
  } else if (named[target.Kind] && named[target.Kind]! in fields) {
    fields[named[target.Kind]!] = target.ID
  } else if (byID.has(target.Kind) && "ID" in fields) {
    fields.ID = target.ID
  }
  return { Verb: op.Verb, Op: fields }
}

/**
 * What the person did, as the behavior trace calls it: took back a
 * correction or a rule, set or revised a rule, or corrected a result.
 */
export function feedback(type: string, revokes: string, ops: LoggedOp[]): TraceEvent["kind"] {
  if (revokes || ops.some((op) => op.Verb === "revoke rule")) return "revoked"
  if (type === "rule") return "rule-added"
  return "corrected"
}

/** The idempotency key a correction is sent under, and the content last sent under it. */
export interface Keyed {
  key: string
  sent?: string
}

/**
 * The key to send content under: the same key for the same content, so that
 * sending again after a lost answer is not a second correction; a new key,
 * from fresh, once the content was revised after it was sent, since a key
 * belongs for good to the first content sent under it.
 */
export function keyFor(keyed: Keyed, content: string, fresh: () => string): Keyed {
  if (keyed.sent === undefined || keyed.sent === content) return { key: keyed.key, sent: content }
  return { key: fresh(), sent: content }
}

/**
 * The behavior trace's event of the correction c, on record as request r:
 * keyed by the correction, so that a receipt coming back again records
 * nothing twice, and pointing at its formal record; with the conversation
 * whose assistant proposed it in view, if one did.
 */
export function correctionEvent(c: Correction, r: ChangeRequest, assistedBy?: string): Done {
  const kind = feedback(c.Type, c.Revokes, c.Ops)
  return {
    id: `${kind}:${r.ID}`,
    kind,
    target: { kind: c.Target.Kind, id: c.Target.ID, version: c.Base },
    ...(assistedBy ? { context: [{ kind: "assistant-conversation", id: assistedBy }] } : {}),
    reason: c.Reason,
    result: { kind: "correction", id: r.ID, version: r.Version },
  }
}
