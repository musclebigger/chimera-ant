import { describe, expect, it } from "vitest"

import { correctionEvent, feedback, fillTarget, keyFor } from "@/features/kcp/correction"

describe("fillTarget", () => {
  it("fills Kind and ID for invalidating or deprecating", () => {
    expect(fillTarget({ Verb: "invalidate", Op: { Kind: "", ID: "", Reason: "" } }, { Kind: "node", ID: "N1" })).toEqual({
      Verb: "invalidate",
      Op: { Kind: "node", ID: "N1", Reason: "" },
    })
  })

  it("fills Kind and Object for a recheck's outcome", () => {
    expect(fillTarget({ Verb: "resolve recheck", Op: { Kind: "", Object: "", Outcome: "" } }, { Kind: "relation", ID: "R1" }).Op).toEqual({
      Kind: "relation",
      Object: "R1",
      Outcome: "",
    })
  })

  it("fills the field of the target's kind", () => {
    expect(fillTarget({ Verb: "classify node", Op: { Node: "", Concept: "" } }, { Kind: "node", ID: "N/1" }).Op).toEqual({
      Node: "N/1",
      Concept: "",
    })
    expect(fillTarget({ Verb: "move index", Op: { Index: "", Parent: "" } }, { Kind: "index", ID: "X1" }).Op).toEqual({
      Index: "X1",
      Parent: "",
    })
  })

  it("fills ID for the kinds an operation names by it", () => {
    expect(fillTarget({ Verb: "settle unresolved", Op: { ID: "", State: "", Basis: "" } }, { Kind: "unresolved", ID: "U1" }).Op).toEqual({
      ID: "U1",
      State: "",
      Basis: "",
    })
  })

  it("leaves alone an operation that names no such object", () => {
    const op = { Verb: "merge nodes", Op: { Into: "", Nodes: [] } }
    expect(fillTarget(op, { Kind: "node", ID: "N1" })).toEqual(op)
    expect(fillTarget({ Verb: "add node", Op: { ID: "", Domain: "" } }, { Kind: "node", ID: "N1" }).Op).toEqual({ ID: "", Domain: "" })
  })
})

describe("feedback", () => {
  it("is a revocation when a correction or a rule is taken back", () => {
    expect(feedback("consolidation", "req-1", [])).toBe("revoked")
    expect(feedback("rule", "", [{ Verb: "revoke rule", Op: {} }])).toBe("revoked")
  })

  it("is a rule added for setting a rule, and a correction otherwise", () => {
    expect(feedback("rule", "", [{ Verb: "set rule", Op: {} }])).toBe("rule-added")
    expect(feedback("classification", "", [{ Verb: "classify node", Op: {} }])).toBe("corrected")
  })
})

describe("keyFor", () => {
  const fresh = () => "k2"

  it("keeps the key for the first content and for the same content sent again", () => {
    const first = keyFor({ key: "k1" }, "a", fresh)
    expect(first).toEqual({ key: "k1", sent: "a" })
    expect(keyFor(first, "a", fresh)).toEqual({ key: "k1", sent: "a" })
  })

  it("takes a new key once the content was revised after it was sent", () => {
    expect(keyFor({ key: "k1", sent: "a" }, "b", fresh)).toEqual({ key: "k2", sent: "b" })
  })
})

describe("correctionEvent", () => {
  it("is keyed by the correction on record and points at it", () => {
    const c = {
      Person: "auditor",
      Key: "k1",
      Type: "rule",
      Target: { Kind: "rule" as const, ID: "RULE-1" },
      Revokes: "",
      Base: 7,
      Reason: "keep them apart",
      Evidence: [],
      Ops: [{ Verb: "set rule", Op: {} }],
    }
    const r = { ID: "CR-9", Version: 8 } as Parameters<typeof correctionEvent>[1]
    expect(correctionEvent(c, r)).toEqual({
      id: "rule-added:CR-9",
      kind: "rule-added",
      target: { kind: "rule", id: "RULE-1", version: 7 },
      reason: "keep them apart",
      result: { kind: "correction", id: "CR-9", version: 8 },
    })
    expect(correctionEvent(c, r, "conv-1").context).toEqual([{ kind: "assistant-conversation", id: "conv-1" }])
  })
})
