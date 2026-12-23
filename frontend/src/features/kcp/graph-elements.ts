import type { ElementDefinition } from "cytoscape"

import type { Change, Graph } from "@/features/kcp/api"

// A graph from the control plane as Cytoscape elements: classes say what a
// vertex or an edge is and the state it is in, so the stylesheet alone
// decides how each looks.

/** How long a vertex's label may be before it is cut; the whole is in the side panel. */
const labelLength = 28

export function shortLabel(text: string): string {
  const chars = Array.from(text)
  return chars.length > labelLength ? `${chars.slice(0, labelLength).join("")}…` : text
}

/** The classes of a vertex: its kind, its node kind, its state and whether it is refuted or verified. */
function vertexClasses(v: Graph["Vertices"][number]): string {
  const classes: string[] = [v.Kind]
  if (v.NodeKind) classes.push(`k-${v.NodeKind}`)
  classes.push(`s-${v.State}`)
  if (v.Verification) classes.push(`v-${v.Verification}`)
  return classes.join(" ")
}

/** The Cytoscape elements of graph, the vertex keyed focus marked as the one it is drawn around. */
export function toElements(graph: Graph, focus?: string): ElementDefinition[] {
  const vertices: ElementDefinition[] = graph.Vertices.map((v) => ({
    group: "nodes",
    data: { id: v.Key, label: v.Kind === "concept" ? v.Label : shortLabel(v.Label || v.ID) },
    classes: vertexClasses(v) + (v.Key === focus ? " focus" : ""),
  }))
  const edges: ElementDefinition[] = graph.Edges.map((e, i) => ({
    group: "edges",
    data: { id: `e${i}:${e.Kind}:${e.ID ?? ""}:${e.From}>${e.To}`, source: e.From, target: e.To, label: e.Label ?? "" },
    classes: [e.Kind, e.State ? `s-${e.State}` : ""].filter(Boolean).join(" "),
  }))
  return [...vertices, ...edges]
}

/**
 * What the graph looks like, as text: the same for a graph read again
 * unchanged, so a refresh that changed nothing does not lay it out anew.
 */
export function signature(graph: Graph, focus?: string): string {
  return JSON.stringify([focus, graph.Vertices.map((v) => [v.Key, v.Label, v.State, v.Verification]), graph.Edges])
}

/**
 * The graph keys of the objects changes touched, each once. A recheck stands
 * for the object it verifies again, and its ID is that object's kind and ID
 * already (semantic.RecheckID).
 */
export const touched = (changes: Change[] | null) =>
  [...new Set((changes ?? []).map((c) => (c.Kind === "recheck" ? c.Object : `${c.Kind}:${c.Object}`)))]
