import { ChevronDown, ChevronUp } from "lucide-react"
import { type ReactNode, useState } from "react"

import { conceptStyle, edgeKinds, halos, marks, nodeKinds, type NodeKind } from "@/features/kcp/graph-style"
import { cn } from "@/lib/utils"

// What each shape, color, border, halo and line of the graph means, drawn as
// the graph draws it.

/** A node kind's shape, filled with its color, outlined as given. */
function Shape({ kind, ring, width = 0, dash = "", fade = 1 }: { kind: NodeKind; ring?: string; width?: number; dash?: string; fade?: number }) {
  const { color, shape } = nodeKinds[kind]
  const stroke = { stroke: ring ?? "none", strokeWidth: width, strokeDasharray: dash, fill: color, opacity: fade }
  return (
    <svg viewBox="0 0 24 24" className="size-5 shrink-0" aria-hidden>
      {shape === "ellipse" && <circle cx="12" cy="12" r="8" {...stroke} />}
      {shape === "round-rectangle" && <rect x="4" y="4" width="16" height="16" rx="4" {...stroke} />}
      {shape === "diamond" && <polygon points="12,3 21,12 12,21 3,12" {...stroke} />}
      {shape === "hexagon" && <polygon points="7,4 17,4 21,12 17,20 7,20 3,12" {...stroke} />}
    </svg>
  )
}

function Concept() {
  return (
    <svg viewBox="0 0 34 24" className="h-5 w-7 shrink-0" aria-hidden>
      <polygon points="2,5 26,5 32,12 26,19 2,19" fill={conceptStyle.fill} stroke={conceptStyle.border} strokeWidth="1.5" />
    </svg>
  )
}

function Line({ color, dash, arrow, width }: { color: string; dash: string; arrow: boolean; width: number }) {
  return (
    <svg viewBox="0 0 34 12" className="h-3 w-8 shrink-0" aria-hidden>
      <line x1="2" y1="6" x2={arrow ? 25 : 32} y2="6" stroke={color} strokeWidth={width} strokeDasharray={dash} />
      {arrow && <polygon points="24,2 32,6 24,10" fill={color} />}
    </svg>
  )
}

function Halo({ color }: { color: string }) {
  return (
    <svg viewBox="0 0 24 24" className="size-5 shrink-0" aria-hidden>
      <circle cx="12" cy="12" r="11" fill={color} opacity="0.5" />
      <circle cx="12" cy="12" r="6" fill="#64748b" />
    </svg>
  )
}

function Row({ icon, label, meaning, full }: { icon: ReactNode; label: string; meaning: string; full: boolean }) {
  return (
    <div className="flex items-start gap-2" title={full ? undefined : meaning}>
      <div className="flex w-8 shrink-0 justify-center pt-0.5">{icon}</div>
      <div className="min-w-0">
        <span className="font-medium">{label}</span>
        {full && <span className="text-muted-foreground"> · {meaning}</span>}
      </div>
    </div>
  )
}

function Group({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="space-y-1.5">
      <div className="text-[11px] font-semibold tracking-wide text-muted-foreground">{title}</div>
      {children}
    </div>
  )
}

const remembered = "kcp.legend"

/**
 * The graph's legend, laid over it: each mark and its name, narrow so the
 * graph stays in view, what each means a click away (and on hovering a
 * mark). It can be folded away, and starts folded if open is false; once the
 * person folds or unfolds it, it starts as they left it.
 */
export function GraphLegend({ open: initially = true }: { open?: boolean }) {
  const [open, setOpen] = useState(() => {
    const left = localStorage.getItem(remembered)
    return left === null ? initially : left === "open"
  })
  const toggle = () => {
    localStorage.setItem(remembered, open ? "folded" : "open")
    setOpen(!open)
  }
  const [full, setFull] = useState(false)
  return (
    <div
      className={cn(
        "absolute top-2 left-2 z-10 max-h-[calc(100%-1rem)] overflow-y-auto rounded-lg border bg-background/95 text-xs shadow-sm backdrop-blur",
        open ? (full ? "w-80" : "w-44") : "w-auto",
      )}
    >
      <button type="button" className="flex w-full items-center justify-between gap-2 px-3 py-2 font-medium" onClick={toggle} aria-expanded={open}>
        图例
        {open ? <ChevronUp className="size-4" /> : <ChevronDown className="size-4" />}
      </button>
      {open && (
        <div className="space-y-3 border-t px-3 py-2.5">
          <Group title={full ? "节点：知识，形状和颜色是它的认知类别" : "节点"}>
            {(Object.keys(nodeKinds) as NodeKind[]).map((k) => (
              <Row key={k} icon={<Shape kind={k} />} label={nodeKinds[k].label} meaning={nodeKinds[k].meaning} full={full} />
            ))}
            <Row icon={<Concept />} label="概念" meaning="Ontology 里的一个类，节点归在它下面；框里是概念名。" full={full} />
          </Group>
          <Group title={full ? "节点的边框：它现在的状态" : "边框"}>
            {marks.map((m) => (
              <Row
                key={m.label}
                icon={<Shape kind="fact" ring={m.ring} width={m.width} dash={m.dash} fade={m.fade} />}
                label={m.label}
                meaning={m.meaning}
                full={full}
              />
            ))}
          </Group>
          <Group title={full ? "节点的光晕：你正在看什么" : "光晕"}>
            {halos.map((h) => (
              <Row key={h.label} icon={<Halo color={h.color} />} label={h.label} meaning={h.meaning} full={full} />
            ))}
          </Group>
          <Group title="连线">
            {Object.values(edgeKinds).map((e) => (
              <Row key={e.label} icon={<Line color={e.color} dash={e.dash} arrow={e.arrow} width={e.width} />} label={e.label} meaning={e.meaning} full={full} />
            ))}
          </Group>
          <button type="button" className="text-primary hover:underline" onClick={() => setFull(!full)}>
            {full ? "收起说明" : "每一项是什么意思？"}
          </button>
          {full && <p className="text-muted-foreground">鼠标停在图上的节点上看它的全文，点一下看详情。</p>}
        </div>
      )}
    </div>
  )
}
