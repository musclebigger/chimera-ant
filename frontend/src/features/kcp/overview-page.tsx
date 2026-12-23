import type { ReactNode } from "react"
import { Link } from "react-router"

import { Loading, LoadError } from "@/components/query-state"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { useKcpOverview } from "@/features/kcp/api"
import { correctionStatusLabels, kindLabels, runStateLabels, stateLabel } from "@/features/kcp/labels"
import { formatTime } from "@/lib/format"

/** Where the semantic layer stands now. */
export function OverviewPage() {
  const overview = useKcpOverview()
  if (overview.isPending) return <Loading />
  if (overview.isError) return <LoadError error={overview.error} />
  const o = overview.data

  return (
    <div className="grid gap-4 lg:grid-cols-3">
      <Card>
        <CardHeader>
          <CardTitle>版本</CardTitle>
          <CardDescription>每次生效的变更产生下一个语义版本；语义版本绑定它之前最后一次改动的本体版本。</CardDescription>
        </CardHeader>
        <CardContent className="space-y-1 text-sm">
          <Row label="语义版本" value={`v${o.Version}`} />
          <Row label="本体版本" value={o.Ontology ? `第 ${o.Ontology} 版` : "还没有本体"} />
          {o.Now !== o.Version && <Row label="待处理与运行、纠正的计数读自" value={`v${o.Now}（语义层一直在变）`} />}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>待处理</CardTitle>
          <CardDescription>都由 Semantic Agents 旁路处理，不需要人操作，也不阻塞任何流程：纠正和 Agent 的提交照常生效。</CardDescription>
        </CardHeader>
        <CardContent className="space-y-1 text-sm">
          <Row label="未解决项" value={<Link to="/kcp/objects?kind=unresolved" className="text-primary hover:underline">{o.Unresolved}</Link>} />
          <Row label="待 Agent 复核" value={<Link to="/kcp/objects?kind=recheck" className="text-primary hover:underline">{o.Rechecks}</Link>} />
          <Row label="待组织的新候选" value={o.Backlog.New} />
          <Row label="待组织的变更" value={o.Backlog.Changes} />
          <Row label="旁路整理" value={o.Backlog.Running ? `进行中：${o.Backlog.Running}` : "没有进行中的"} />
          {o.Backlog.Runs > 0 && <Row label="上次旁路整理" value={`${o.Backlog.Runs} 项，${formatTime(o.Backlog.Last)}`} />}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>运行与纠正</CardTitle>
          <CardDescription>Semantic Run 按状态计数；人工纠正按当前状态计数。</CardDescription>
        </CardHeader>
        <CardContent className="space-y-1 text-sm">
          {Object.keys(o.Runs).length === 0 && Object.keys(o.Corrections).length === 0 && (
            <p className="text-muted-foreground">还没有运行和纠正。</p>
          )}
          {Object.entries(o.Runs).map(([state, n]) => (
            <Row key={state} label={`运行 · ${runStateLabels[state] ?? state}`} value={<Link to="/kcp/runs" className="text-primary hover:underline">{n}</Link>} />
          ))}
          {Object.entries(o.Corrections).map(([status, n]) => (
            <Row key={status} label={`纠正 · ${correctionStatusLabels[status] ?? status}`} value={<Link to="/kcp/corrections" className="text-primary hover:underline">{n}</Link>} />
          ))}
        </CardContent>
      </Card>
      <Card className="lg:col-span-2">
        <CardHeader>
          <CardTitle>语义对象</CardTitle>
          <CardDescription>按状态计数，失效和已归并的也在内：对象只失效，不删除。</CardDescription>
        </CardHeader>
        <CardContent>
          <div className="grid gap-3 sm:grid-cols-2">
            {Object.entries(o.Objects).map(([kind, states]) => {
              const total = Object.values(states).reduce((a, b) => a + b, 0)
              return (
                <Link key={kind} to={`/kcp/objects?kind=${kind}`} className="rounded-md border p-3 transition-colors hover:bg-muted/50">
                  <div className="flex items-baseline justify-between">
                    <span className="font-medium">{kindLabels[kind as keyof typeof kindLabels] ?? kind}</span>
                    <span className="text-lg font-semibold">{total}</span>
                  </div>
                  <div className="mt-1 text-xs text-muted-foreground">
                    {Object.entries(states)
                      .map(([state, n]) => `${stateLabel(state)} ${n}`)
                      .join(" · ") || "无"}
                  </div>
                </Link>
              )
            })}
          </div>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>语义域</CardTitle>
          <CardDescription>从语义域开始，逐层找到概念、索引和节点。</CardDescription>
        </CardHeader>
        <CardContent className="space-y-2 text-sm">
          {(o.Domains ?? []).length === 0 && <p className="text-muted-foreground">还没有语义域。</p>}
          {(o.Domains ?? []).map((d) => (
            <Link key={d.ID} to={`/kcp/objects?kind=index&domain=${encodeURIComponent(d.ID)}`} className="block rounded-md border p-2 hover:bg-muted/50">
              <div className="font-medium">{d.Name}</div>
              <div className="font-mono text-xs text-muted-foreground">{d.ID}</div>
            </Link>
          ))}
        </CardContent>
      </Card>
    </div>
  )
}

function Row({ label, value }: { label: string; value: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-4">
      <span className="text-muted-foreground">{label}</span>
      <span className="font-medium">{value}</span>
    </div>
  )
}
