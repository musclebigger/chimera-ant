import cytoscape, { type Core, type StylesheetJson } from "cytoscape"
import fcose from "cytoscape-fcose"
import { Maximize2 } from "lucide-react"
import { useEffect, useMemo, useRef } from "react"

import { Button } from "@/components/ui/button"
import type { Graph, Vertex } from "@/features/kcp/api"
import { signature, toElements } from "@/features/kcp/graph-elements"
import { cn } from "@/lib/utils"

cytoscape.use(fcose)

// Colors of the node kinds, the same in the legend.
const kinds = {
  fact: { color: "#2563eb", shape: "ellipse", label: "Fact 事实" },
  entity: { color: "#059669", shape: "round-rectangle", label: "Entity 实体" },
  claim: { color: "#d97706", shape: "diamond", label: "Claim 说法" },
  synthesis: { color: "#7c3aed", shape: "hexagon", label: "Synthesis 综合结论" },
} as const

const style: StylesheetJson = [
  {
    selector: "node",
    style: {
      label: "data(label)",
      "font-size": 12,
      color: "#0f172a",
      "text-valign": "bottom",
      "text-margin-y": 4,
      "text-wrap": "wrap",
      "text-max-width": "140px",
      "text-background-color": "#ffffff",
      "text-background-opacity": 0.85,
      "text-background-padding": "2px",
      "min-zoomed-font-size": 5,
      width: 28,
      height: 28,
      "border-width": 2,
      "border-color": "#ffffff",
      "background-color": "#64748b",
    },
  },
  ...Object.entries(kinds).map(([kind, k]) => ({
    selector: `node.k-${kind}`,
    style: { "background-color": k.color, shape: k.shape },
  })),
  {
    selector: "node.concept",
    style: {
      shape: "round-tag",
      width: 92,
      height: 30,
      "background-color": "#f1f5f9",
      "border-color": "#334155",
      "border-width": 1.5,
      "font-weight": "bold",
      "font-size": 13,
      "text-valign": "center",
      "text-margin-y": 0,
      "text-background-opacity": 0,
      "text-max-width": "84px",
    },
  },
  { selector: "node.s-unclassified", style: { "border-style": "dashed", "border-color": "#0f172a" } },
  { selector: "node.s-merged", style: { opacity: 0.55, "border-style": "dotted", "border-color": "#475569" } },
  { selector: "node.s-invalidated", style: { opacity: 0.3, "border-style": "dashed", "border-color": "#94a3b8" } },
  { selector: "node.v-verified", style: { "border-color": "#16a34a", "border-width": 3 } },
  { selector: "node.v-refuted", style: { "border-color": "#dc2626", "border-width": 4 } },
  { selector: "node.focus", style: { width: 40, height: 40, "underlay-color": "#fbbf24", "underlay-padding": 6, "underlay-opacity": 0.5 } },
  { selector: "node:selected", style: { "underlay-color": "#0ea5e9", "underlay-padding": 7, "underlay-opacity": 0.45 } },
  {
    selector: "edge",
    style: {
      width: 1.5,
      "curve-style": "bezier",
      "line-color": "#94a3b8",
      "target-arrow-color": "#94a3b8",
      "target-arrow-shape": "triangle",
      "arrow-scale": 0.8,
      label: "data(label)",
      "font-size": 11,
      color: "#334155",
      "text-rotation": "autorotate",
      "text-background-color": "#ffffff",
      "text-background-opacity": 0.9,
      "text-background-padding": "1px",
    },
  },
  { selector: "edge.relation", style: { "line-color": "#64748b", "target-arrow-color": "#64748b", width: 2 } },
  { selector: "edge.classified", style: { "line-style": "dashed", "line-color": "#cbd5e1", "target-arrow-shape": "none", width: 1 } },
  { selector: "edge.merged", style: { "line-style": "dotted", "line-color": "#475569", "target-arrow-color": "#475569", width: 2.5 } },
  { selector: "edge.derived", style: { "line-style": "dashed", "line-color": "#7c3aed", "target-arrow-color": "#7c3aed" } },
  { selector: "edge.s-invalidated", style: { opacity: 0.3 } },
  { selector: ".faded", style: { opacity: 0.12 } },
  { selector: "node.highlight", style: { "underlay-color": "#f59e0b", "underlay-padding": 8, "underlay-opacity": 0.55 } },
  { selector: "edge.highlight", style: { "line-color": "#d97706", "target-arrow-color": "#d97706", width: 3 } },
]

/**
 * A knowledge graph, laid out by force: nodes by kind and state, concepts as
 * tags, relations with their type. Selecting a vertex brings its neighbours
 * forward; it is told to onSelect, and nothing selected as undefined.
 */
export function GraphView({
  graph,
  focus,
  highlight = [],
  onSelect,
  className,
}: {
  graph: Graph
  focus?: string
  /** The keys of the vertices to bring forward, the rest faded; none, all as they are. */
  highlight?: string[]
  onSelect?: (vertex: Vertex | undefined) => void
  className?: string
}) {
  const container = useRef<HTMLDivElement>(null)
  const cy = useRef<Core>(null)
  const select = useRef(onSelect)
  const vertices = useRef(graph.Vertices)
  useEffect(() => {
    select.current = onSelect
    vertices.current = graph.Vertices
  })
  // Laid out anew only when what the graph shows changes: a refresh that
  // changed nothing keeps the layout the person is looking at.
  const shape = signature(graph, focus)
  const elements = useMemo(() => toElements(graph, focus), [shape]) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (!container.current) return
    const instance = cytoscape({
      container: container.current,
      elements,
      style,
      layout: {
        name: "fcose",
        animate: false,
        randomize: true,
        nodeRepulsion: () => 16000,
        idealEdgeLength: () => 120,
        nodeSeparation: 100,
        gravity: 0.4,
        gravityRangeCompound: 1.5,
        packComponents: true,
        padding: 40,
      } as cytoscape.LayoutOptions,
      minZoom: 0.15,
      maxZoom: 3,
    })
    instance.on("tap", "node", (event) => {
      const node = event.target
      instance.elements().addClass("faded")
      node.closedNeighborhood().removeClass("faded")
      select.current?.(vertices.current.find((v) => v.Key === node.id()))
    })
    instance.on("tap", (event) => {
      if (event.target !== instance) return
      instance.elements().removeClass("faded")
      select.current?.(undefined)
    })
    cy.current = instance
    return () => {
      instance.destroy()
      cy.current = null
    }
  }, [elements])

  // Brought forward without laying the graph out again.
  const lit = JSON.stringify([...new Set(highlight)].sort())
  useEffect(() => {
    const instance = cy.current
    if (!instance) return
    const keys = new Set<string>(JSON.parse(lit))
    instance.elements().removeClass("highlight faded")
    if (keys.size === 0) return
    const on = instance.nodes().filter((n) => keys.has(n.id()))
    on.addClass("highlight")
    on.edgesWith(on).addClass("highlight")
    instance.elements().not(on.union(on.edgesWith(on))).addClass("faded")
  }, [lit, elements])

  return (
    <div className={cn("relative overflow-hidden rounded-lg border bg-[radial-gradient(#e2e8f0_1px,transparent_1px)] [background-size:16px_16px]", className)}>
      <div ref={container} className="size-full" />
      <Button size="icon" variant="outline" className="absolute top-2 right-2 size-8 bg-background" onClick={() => cy.current?.fit(undefined, 30)} aria-label="适应窗口">
        <Maximize2 className="size-4" />
      </Button>
    </div>
  )
}

/** What the colors, shapes and lines of the graph mean. */
export function GraphLegend() {
  return (
    <div className="flex flex-wrap gap-x-5 gap-y-1.5 text-xs text-muted-foreground">
      {Object.values(kinds).map((k) => (
        <span key={k.label} className="flex items-center gap-1.5">
          <span className="inline-block size-3 rounded-sm" style={{ backgroundColor: k.color }} />
          {k.label}
        </span>
      ))}
      <span className="flex items-center gap-1.5">
        <span className="inline-block h-3 w-4 rounded-sm border border-slate-700 bg-slate-100" />
        概念
      </span>
      <span className="flex items-center gap-1.5">
        <span className="inline-block size-3 rounded-full border-[3px] border-red-600" />
        被反驳
      </span>
      <span className="flex items-center gap-1.5">
        <span className="inline-block size-3 rounded-full border-2 border-green-600" />
        成立
      </span>
      <span className="flex items-center gap-1.5">
        <span className="inline-block size-3 rounded-full border border-dashed border-slate-900" />
        未分类
      </span>
      <span>淡色：已归并 / 已失效</span>
      <span>实线箭头：关系 · 点线：归并到 · 紫色虚线：综合依据 · 浅灰虚线：归类</span>
    </div>
  )
}
