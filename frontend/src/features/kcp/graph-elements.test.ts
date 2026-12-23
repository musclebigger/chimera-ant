import { describe, expect, it } from "vitest"

import type { Graph } from "@/features/kcp/api"
import { shortLabel, signature, toElements } from "@/features/kcp/graph-elements"

const graph: Graph = {
  Version: 3,
  Truncated: false,
  Vertices: [
    { Key: "node:N1", Kind: "node", ID: "N1", Label: "商户 Crossfit_Hanna", State: "classified", NodeKind: "entity", Verification: "refuted" },
    { Key: "node:N2", Kind: "node", ID: "N2", Label: "", State: "invalidated", NodeKind: "fact" },
    { Key: "concept:C1", Kind: "concept", ID: "C1", Label: "商户", State: "active" },
  ],
  Edges: [
    { Kind: "classified", From: "node:N1", To: "concept:C1" },
    { Kind: "relation", ID: "R1", From: "node:N2", To: "node:N1", Label: "about", State: "active" },
  ],
}

describe("toElements", () => {
  it("classes each vertex by kind, node kind, state and verification, and marks the focus", () => {
    const elements = toElements(graph, "node:N1")
    expect(elements[0]).toEqual({ group: "nodes", data: { id: "node:N1", label: "商户 Crossfit_Hanna" }, classes: "node k-entity s-classified v-refuted focus" })
    expect(elements[1].data.label).toBe("N2")
    expect(elements[2].classes).toBe("concept s-active")
  })

  it("keys each edge apart, with its kind and state", () => {
    const [, , , classified, relation] = toElements(graph)
    expect(classified).toMatchObject({ group: "edges", data: { source: "node:N1", target: "concept:C1", label: "" }, classes: "classified" })
    expect(relation).toMatchObject({ data: { source: "node:N2", target: "node:N1", label: "about" }, classes: "relation s-active" })
    expect(classified.data.id).not.toBe(relation.data.id)
  })
})

describe("shortLabel", () => {
  it("cuts a long label by characters, not bytes", () => {
    expect(shortLabel("短")).toBe("短")
    expect(shortLabel("一".repeat(30))).toBe(`${"一".repeat(28)}…`)
  })
})

describe("signature", () => {
  it("is the same for a graph read again unchanged, and differs when a state changes or the focus moves", () => {
    const again: Graph = JSON.parse(JSON.stringify(graph))
    expect(signature(again)).toBe(signature(graph))
    again.Vertices[0].State = "merged"
    expect(signature(again)).not.toBe(signature(graph))
    expect(signature(graph, "node:N2")).not.toBe(signature(graph))
  })
})
