import type { ReactNode } from "react"
import { Link } from "react-router"

import { Skeleton } from "@/components/ui/skeleton"
import { useKcpOverview } from "@/features/kcp/api"
import { cn } from "@/lib/utils"

/**
 * Where the semantic layer stands now, in one line above the graph: its
 * version, how much there is, what is left open and what people corrected,
 * each leading to where it is looked into. What is left open is the Semantic
 * Agents' to handle beside the main line; nothing in it waits for a person.
 */
export function OverviewStrip() {
  const overview = useKcpOverview()
  if (overview.isPending) return <Skeleton className="h-16 w-full" />
  if (overview.isError) return null
  const o = overview.data
  const live = (kind: keyof typeof o.Objects) =>
    Object.entries(o.Objects[kind] ?? {})
      .filter(([state]) => !["invalidated", "merged", "revoked"].includes(state))
      .reduce((n, [, count]) => n + count, 0)
  const corrections = Object.values(o.Corrections).reduce((a, b) => a + b, 0)
  const running = Object.entries(o.Runs).find(([state]) => state === "running")?.[1] ?? 0

  return (
    <div className="grid grid-cols-2 divide-x divide-y rounded-lg border bg-background sm:grid-cols-4 lg:grid-cols-8 lg:divide-y-0">
      <Stat label="语义版本" value={`v${o.Version}`} hint={o.Ontology ? `本体第 ${o.Ontology} 版` : "还没有本体"} />
      <Stat label="节点" value={live("node")} to="/kcp/list?kind=node" hint={`未分类 ${o.Objects.node?.unclassified ?? 0}`} />
      <Stat label="概念" value={live("concept")} to="/kcp/list?kind=concept" hint={`关系类型 ${live("relation_type")}`} />
      <Stat label="关系" value={live("relation")} to="/kcp/list?kind=relation" hint={`证据 ${live("evidence")}`} />
      <Stat label="未解决项" value={o.Unresolved} to="/kcp/list?kind=unresolved" hint="Agent 后续组织" attention={o.Unresolved > 0} />
      <Stat label="待 Agent 复核" value={o.Rechecks} to="/kcp/list?kind=recheck" hint="旁路处理，不需人操作" attention={o.Rechecks > 0} />
      <Stat
        label="待组织"
        value={o.Backlog.New + o.Backlog.Changes}
        hint={o.Backlog.Running ? `旁路整理进行中` : `新候选 ${o.Backlog.New} · 变更 ${o.Backlog.Changes}`}
      />
      <Stat label="人工纠正" value={corrections} to="/kcp/corrections" hint={running ? `运行中的 Run ${running}` : `规则 ${live("rule")}`} />
      {o.Now !== o.Version && (
        <p className="col-span-full px-4 py-1.5 text-xs text-muted-foreground">待组织、运行和纠正的计数读自 v{o.Now}：语义层一直在变。</p>
      )}
    </div>
  )
}

function Stat({ label, value, hint, to, attention }: { label: string; value: ReactNode; hint?: string; to?: string; attention?: boolean }) {
  const body = (
    <>
      <div className="text-xs text-muted-foreground">{label}</div>
      <div className={cn("text-xl font-semibold tabular-nums", attention && "text-amber-600")}>{value}</div>
      {hint && <div className="truncate text-xs text-muted-foreground">{hint}</div>}
    </>
  )
  if (!to) return <div className="px-4 py-2.5">{body}</div>
  return (
    <Link to={to} className="px-4 py-2.5 transition-colors hover:bg-muted/50">
      {body}
    </Link>
  )
}
