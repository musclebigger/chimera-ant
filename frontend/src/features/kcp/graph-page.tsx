import { Crosshair, ExternalLink, Undo2 } from "lucide-react"
import { useState } from "react"
import { Link, useSearchParams } from "react-router"

import { Loading, LoadError } from "@/components/query-state"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { useKcpGraph, useKcpObjects, useKcpOverview, type Vertex } from "@/features/kcp/api"
import { GraphLegend, GraphView } from "@/features/kcp/graph-view"
import { kindLabels } from "@/features/kcp/labels"
import { OverviewStrip } from "@/features/kcp/overview-strip"
import { StateBadge } from "@/features/kcp/parts"
import { ObjectFilter } from "@/features/kcp/scope-filters"
import { objectPath, useVersion } from "@/features/kcp/version"
import { cn } from "@/lib/utils"

const verifications: Record<string, string> = { verified: "成立", refuted: "被反驳", unverified: "未验证" }

/**
 * The knowledge graph, the panel's way in: the nodes of a scope, or around
 * one node, with the concepts they are classified under and what ties them.
 * A person narrows it by domain, index and concept, or picks a node and goes
 * out from it step by step, and opens what they pick; the whole layer is never
 * drawn at once beyond a limit. Above it, how the layer stands now.
 */
export function GraphPage() {
  const [params, setParams] = useSearchParams()
  const version = useVersion()
  const focus = params.get("focus") ?? undefined
  const depth = Number(params.get("depth")) || 1
  // The graph is read at a version named, the one chosen or the current
  // one, so it is read again only when the layer moves, not on every poll.
  const overview = useKcpOverview()
  const at = version ?? overview.data?.Version
  const graph = useKcpGraph(
    focus
      ? { version: at, focus, depth }
      : { version: at, domain: params.get("domain") ?? undefined, index: params.get("index") ?? undefined, concept: params.get("concept") ?? undefined },
    at !== undefined,
  )
  // The key of the vertex selected: what it says is read from the graph as
  // it is refreshed.
  const [selectedKey, setSelectedKey] = useState<string>()
  const selected = graph.data?.Vertices.find((v) => v.Key === selectedKey)

  const go = (next: Record<string, string | undefined>) => {
    const search = new URLSearchParams()
    if (version !== undefined) search.set("version", String(version))
    for (const [name, value] of Object.entries(next)) if (value) search.set(name, value)
    setSelectedKey(undefined)
    setParams(search, { replace: true })
  }
  const scope = (name: string, value?: string) => {
    const next = Object.fromEntries(["domain", "index", "concept"].map((n) => [n, params.get(n) ?? undefined]))
    go({ ...next, [name]: value })
  }

  return (
    <div className="space-y-3">
      {version === undefined && <OverviewStrip />}
      <div className="flex flex-wrap items-center gap-2">
        {focus ? (
          <>
            <Badge variant="secondary" className="gap-1 py-1">
              <Crosshair className="size-3.5" />
              以 <span className="font-mono">{focus}</span> 为中心
            </Badge>
            <span className="text-sm text-muted-foreground">展开</span>
            {[1, 2, 3].map((d) => (
              <Button key={d} size="sm" variant={d === depth ? "default" : "outline"} onClick={() => go({ focus, depth: String(d) })}>
                {d} 步
              </Button>
            ))}
            <Button size="sm" variant="ghost" onClick={() => go({})}>
              <Undo2 className="size-4" />
              回到范围视图
            </Button>
          </>
        ) : (
          <>
            <ObjectFilter kind="domain" scope="domain" version={version} value={params.get("domain") ?? undefined} disabled={false} onChange={(v) => scope("domain", v)} />
            <ObjectFilter kind="index" scope="index" version={version} value={params.get("index") ?? undefined} disabled={false} onChange={(v) => scope("index", v)} />
            <ObjectFilter kind="concept" scope="concept" version={version} value={params.get("concept") ?? undefined} disabled={false} onChange={(v) => scope("concept", v)} />
          </>
        )}
      </div>
      <div className="grid gap-3 lg:grid-cols-[minmax(0,1fr)_18rem]">
        <div className="space-y-2">
          {at === undefined && overview.isError ? (
            <LoadError error={overview.error} />
          ) : graph.isPending ? (
            <Loading />
          ) : graph.isError ? (
            <LoadError error={graph.error} />
          ) : graph.data.Vertices.length === 0 ? (
            <div className="flex h-[36rem] items-center justify-center rounded-lg border border-dashed text-sm text-muted-foreground">这个范围里没有节点。</div>
          ) : (
            <>
              <GraphView
                graph={graph.data}
                focus={focus ? `node:${focus}` : undefined}
                onSelect={(v) => setSelectedKey(v?.Key)}
                className={cn("h-[36rem]", graph.isPlaceholderData && "opacity-60")}
              />
              <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
                <span>
                  {graph.data.Vertices.filter((v) => v.Kind === "node").length} 个节点、{graph.data.Edges.length} 条边，读自版本 v{graph.data.Version}
                  {graph.data.Truncated && "；节点太多，只画了一部分，缩小范围或从一个节点展开"}
                </span>
                <span>点选节点看详情，拖动画布、滚轮缩放</span>
              </div>
            </>
          )}
          <GraphLegend />
        </div>
        <SidePanel
          vertex={selected}
          version={version}
          onFocus={(id) => go({ focus: id })}
          onConcept={(id) => go({ concept: id })}
          onDomain={(id) => go({ domain: id })}
        />
      </div>
    </div>
  )
}

function SidePanel({
  vertex: v,
  version,
  onFocus,
  onConcept,
  onDomain,
}: {
  vertex?: Vertex
  version?: number
  onFocus: (id: string) => void
  onConcept: (id: string) => void
  onDomain: (id: string) => void
}) {
  const domains = useKcpObjects({ kind: "domain", version }, !v)
  if (!v) {
    return (
      <Card className="h-fit">
        <CardContent className="space-y-3 py-4 text-sm">
          <p className="text-muted-foreground">在图上点一个节点或概念，这里显示它是什么，可以从它展开，或者打开它的证据链。也可以从一个语义域开始：</p>
          {(domains.data?.Items ?? [])
            .filter((d) => d.State === "active")
            .map((d) => (
              <button
                key={d.ID}
                type="button"
                className="block w-full rounded-md border p-2 text-left transition-colors hover:bg-muted/50"
                onClick={() => onDomain(d.ID)}
              >
                <div className="font-medium">{d.Label}</div>
                <div className="font-mono text-xs text-muted-foreground">{d.ID}</div>
              </button>
            ))}
        </CardContent>
      </Card>
    )
  }
  return (
    <Card className="h-fit">
      <CardContent className="space-y-3 py-4 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant="outline">{kindLabels[v.Kind]}</Badge>
          {v.NodeKind && <Badge variant="outline">{v.NodeKind}</Badge>}
          <StateBadge state={v.State} />
          {v.Verification && (
            <Badge variant={v.Verification === "refuted" ? "destructive" : "secondary"}>验证：{verifications[v.Verification] ?? v.Verification}</Badge>
          )}
        </div>
        <div className="font-mono text-xs break-all text-muted-foreground">{v.ID}</div>
        <p className="leading-relaxed">{v.Label}</p>
        {v.Domain && (
          <p className="text-xs text-muted-foreground">
            语义域 <span className="font-mono">{v.Domain}</span>
          </p>
        )}
        <div className="flex flex-col gap-2">
          {v.Kind === "node" ? (
            <Button size="sm" variant="outline" onClick={() => onFocus(v.ID)}>
              <Crosshair className="size-4" />
              以它为中心展开
            </Button>
          ) : (
            <Button size="sm" variant="outline" onClick={() => onConcept(v.ID)}>
              只看这个概念的节点
            </Button>
          )}
          <Button asChild size="sm">
            <Link to={objectPath(v.Kind, v.ID, version)}>
              <ExternalLink className="size-4" />
              {v.Kind === "node" ? "打开详情与证据链" : "打开详情"}
            </Link>
          </Button>
          <Link to={`/kcp/diff?object=${encodeURIComponent(v.ID)}`} className="text-center text-xs text-primary hover:underline">
            它相关的变更
          </Link>
        </div>
      </CardContent>
    </Card>
  )
}
