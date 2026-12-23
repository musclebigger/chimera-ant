import cytoscape, { type Core, type StylesheetJson } from "cytoscape"
import fcose from "cytoscape-fcose"
import { Maximize2 } from "lucide-react"
import { useEffect, useMemo, useRef, useState } from "react"

import { Button } from "@/components/ui/button"
import type { Graph, Vertex } from "@/features/kcp/api"
import { signature, toElements } from "@/features/kcp/graph-elements"
import { GraphLegend } from "@/features/kcp/graph-legend"
import { conceptStyle, edgeKinds, halos, marks, nodeKinds, type NodeKind } from "@/features/kcp/graph-style"
import { kindLabels, stateLabel } from "@/features/kcp/labels"
import { cn } from "@/lib/utils"

cytoscape.use(fcose)

/** A dash pattern as Cytoscape takes it. */
const pattern = (dash: string) => dash.split(" ").map(Number)

// Drawn from the same definitions the legend explains.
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
  ...Object.entries(nodeKinds).map(([kind, k]) => ({
    selector: `node.k-${kind}`,
    style: { "background-color": k.color, shape: k.shape },
  })),
  {
    selector: "node.concept",
    style: {
      shape: "round-tag",
      width: 92,
      height: 30,
      "background-color": conceptStyle.fill,
      "border-color": conceptStyle.border,
      "border-width": 1.5,
      "font-weight": "bold",
      "font-size": 13,
      "text-valign": "center",
      "text-margin-y": 0,
      "text-background-opacity": 0,
      "text-max-width": "84px",
    },
  },
  ...marks.map((m) => ({
    selector: m.selector,
    style: {
      "border-color": m.ring,
      "border-width": m.width,
      "border-style": m.dash === "" ? "solid" : m.dash.startsWith("1 ") ? "dotted" : "dashed",
      opacity: m.fade,
    },
  })),
  { selector: "node.focus", style: { width: 40, height: 40 } },
  ...halos.map((h) => ({ selector: h.selector, style: { "underlay-color": h.color, "underlay-padding": 7, "underlay-opacity": 0.5 } })),
  {
    selector: "edge",
    style: {
      "curve-style": "bezier",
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
  ...Object.entries(edgeKinds).map(([kind, e]) => ({
    selector: `edge.${kind}`,
    style: {
      width: e.width,
      "line-color": e.color,
      "target-arrow-color": e.color,
      "target-arrow-shape": e.arrow ? "triangle" : "none",
      ...(e.dash === "" ? { "line-style": "solid" } : { "line-style": "dashed", "line-dash-pattern": pattern(e.dash) }),
    },
  })),
  { selector: "edge.s-invalidated", style: { opacity: 0.3 } },
  { selector: ".faded", style: { opacity: 0.12 } },
  { selector: "edge.highlight", style: { "line-color": "#d97706", "target-arrow-color": "#d97706", width: 3 } },
] as StylesheetJson

const verifications: Record<string, string> = { verified: "成立", refuted: "被反驳", unverified: "未验证" }

/**
 * A knowledge graph, laid out by force: nodes by kind and state, concepts as
 * tags, relations with their type, its legend laid over it. Hovering a vertex
 * tells what it is and says it in full; selecting one brings its neighbours
 * forward, and is told to onSelect, nothing selected as undefined.
 */
export function GraphView({
  graph,
  focus,
  highlight = [],
  legend = true,
  onSelect,
  className,
}: {
  graph: Graph
  focus?: string
  /** The keys of the vertices to bring forward, the rest faded; none, all as they are. */
  highlight?: string[]
  /** Whether the legend starts unfolded. */
  legend?: boolean
  onSelect?: (vertex: Vertex | undefined) => void
  className?: string
}) {
  const container = useRef<HTMLDivElement>(null)
  const [hover, setHover] = useState<{ vertex: Vertex; x: number; y: number }>()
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
    instance.on("mouseover", "node", (event) => {
      const vertex = vertices.current.find((v) => v.Key === event.target.id())
      const at = event.renderedPosition
      if (vertex) setHover({ vertex, x: at.x, y: at.y })
    })
    instance.on("mouseout", "node", () => setHover(undefined))
    instance.on("viewport", () => setHover(undefined))
    instance.on("tap", (event) => {
      if (event.target !== instance) return
      instance.elements().removeClass("faded")
      select.current?.(undefined)
    })
    cy.current = instance
    // Cytoscape follows the window, not its container: the container is
    // resized with the panels beside it. Fitted to it again until the person
    // pans or zooms; after that, what they look at stays.
    let moved = false
    instance.on("dragpan scrollzoom pinchzoom", () => {
      moved = true
    })
    const resized = new ResizeObserver(() => {
      instance.resize()
      if (!moved) instance.fit(undefined, 30)
    })
    resized.observe(container.current)
    return () => {
      resized.disconnect()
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
      <GraphLegend open={legend} />
      {hover && <Tooltip {...hover} />}
      <Button size="icon" variant="outline" className="absolute top-2 right-2 size-8 bg-background" onClick={() => cy.current?.fit(undefined, 30)} aria-label="适应窗口">
        <Maximize2 className="size-4" />
      </Button>
    </div>
  )
}

/** What a hovered vertex is, and what it says in full. */
function Tooltip({ vertex: v, x, y }: { vertex: Vertex; x: number; y: number }) {
  const kind = v.NodeKind && v.NodeKind in nodeKinds ? nodeKinds[v.NodeKind as NodeKind].label : kindLabels[v.Kind]
  return (
    <div className="pointer-events-none absolute z-20 max-w-xs rounded-md border bg-background px-3 py-2 text-xs shadow-md" style={{ left: x + 16, top: y + 16 }}>
      <div className="font-medium">
        {kind} · {stateLabel(v.State)}
        {v.Verification && ` · ${verifications[v.Verification] ?? v.Verification}`}
      </div>
      <div className="mt-1 leading-relaxed">{v.Label || v.ID}</div>
      <div className="mt-1 font-mono text-muted-foreground">{v.ID}</div>
    </div>
  )
}
