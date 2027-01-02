import { Bot, Crosshair, ExternalLink, Search, Undo2, X } from "lucide-react"
import { type ReactNode, useState } from "react"
import { useDefaultLayout } from "react-resizable-panels"
import { Link, useSearchParams } from "react-router"

import { Loading, LoadError } from "@/components/query-state"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { ResizableHandle, ResizablePanel, ResizablePanelGroup } from "@/components/ui/resizable"
import { type Item, type Kind, useKcpDiff, useKcpGraph, useKcpObjects, useKcpOverview, type Vertex } from "@/features/kcp/api"
import { ActivityPanel } from "@/features/kcp/activity-panel"
import { AssistantPanel } from "@/features/kcp/assistant-panel"
import { GraphView } from "@/features/kcp/graph-view"
import { kindLabels } from "@/features/kcp/labels"
import { OverviewStrip } from "@/features/kcp/overview-strip"
import { Empty, StateBadge } from "@/features/kcp/parts"
import { touched } from "@/features/kcp/graph-elements"
import { ProposalEntry } from "@/features/kcp/records"
import { ObjectFilter } from "@/features/kcp/scope-filters"
import { recordsUntil, useSource } from "@/features/kcp/source"
import { objectPath, useVersion } from "@/features/kcp/version"
import { useMedia } from "@/lib/use-media"
import { cn } from "@/lib/utils"

const verifications: Record<string, string> = { verified: "成立", refuted: "被反驳", unverified: "未验证" }

/**
 * The panel itself: the knowledge graph, and beside it everything about the
 * layer. The graph shows the nodes of a scope, or around one node, with the
 * concepts they are classified under and what ties them; a person narrows it
 * by domain, index and concept, searches for an object, or goes out from a
 * node step by step. Beside it, what happened and what is left open
 * (proposals, corrections, Semantic Runs, open items), each brought forward on
 * the graph when picked; or, a vertex selected, what it is and how it came to
 * be. Above, how the layer stands now.
 *
 * It fills the window: on a wide one the graph and the side panel stand side
 * by side, as high as the window leaves them, the person dragging what parts
 * them (and the panel keeping its width next time); on a narrow one they stack.
 */
export function GraphPage() {
  const [params, setParams] = useSearchParams()
  const { readOnly } = useSource()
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
  // The side panel's part shown: the selected vertex's details, the
  // assistant, or what happens to the layer. A layer only looked at has no
  // assistant.
  const resting = readOnly ? "changes" : "assistant"
  const [side, setSide] = useState<string>(resting)
  const [highlight, setHighlight] = useState<string[]>([])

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
    <div className="flex min-h-0 flex-1 flex-col gap-2">
      {version === undefined && <OverviewStrip onPick={setSide} />}
      <div className="flex shrink-0 flex-wrap items-center gap-2">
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
        <SearchBox version={version} onNode={(id) => go({ focus: id })} onConcept={(id) => go({ concept: id })} />
      </div>
      <Workspace
        graph={
          <div className="flex h-full min-h-0 flex-col gap-2">
            {at === undefined && overview.isError ? (
              <LoadError error={overview.error} />
            ) : graph.isPending ? (
              <Loading />
            ) : graph.isError ? (
              <LoadError error={graph.error} />
            ) : graph.data.Vertices.length === 0 ? (
              <div className="flex flex-1 items-center justify-center rounded-lg border border-dashed text-sm text-muted-foreground">这个范围里没有节点。</div>
            ) : (
              <>
                <GraphView
                  graph={graph.data}
                  focus={focus ? `node:${focus}` : undefined}
                  highlight={highlight}
                  onSelect={(v) => {
                    setSelectedKey(v?.Key)
                    if (v) setSide("detail")
                    else if (side === "detail") setSide(resting)
                  }}
                  legend={false}
                  className={cn("min-h-0 flex-1", graph.isPlaceholderData && "opacity-60")}
                />
                <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
                  <span>
                    {graph.data.Vertices.filter((v) => v.Kind === "node").length} 个节点、{graph.data.Edges.length} 条边，读自版本 v{graph.data.Version}
                    {graph.data.Truncated && "；节点太多，只画了一部分，缩小范围或从一个节点展开"}
                    {highlight.length > 0 && (
                      <button type="button" className="ml-2 text-primary hover:underline" onClick={() => setHighlight([])}>
                        清除标出
                      </button>
                    )}
                  </span>
                  <span>点选节点看详情，拖动画布、滚轮缩放</span>
          </div>
        </>
      )}
          </div>
        }
        side={
          <Card className="h-full gap-0 py-0">
            <CardContent className="flex min-h-0 flex-1 flex-col px-3 py-3">
              <ActivityPanel
                tab={side === "detail" && !selected ? resting : side}
                onTab={setSide}
                onHighlight={setHighlight}
                version={version}
                before={[
                  ...(selected
                    ? [
                        {
                          value: "detail",
                          label: "详情",
                          content: (
                            <VertexPanel
                              vertex={selected}
                              version={version}
                              onClose={() => {
                                setSelectedKey(undefined)
                                setSide(resting)
                              }}
                              onAsk={() => setSide("assistant")}
                              onFocus={(id) => go({ focus: id })}
                              onConcept={(id) => go({ concept: id })}
                              onHighlight={setHighlight}
                            />
                          ),
                        },
                      ]
                    : []),
                  ...(readOnly
                    ? []
                    : [
                        {
                          value: "assistant",
                          label: "助理",
                          content: (
                            <AssistantPanel
                              context={{
                                version,
                                focus,
                                domain: params.get("domain") ?? undefined,
                                index: params.get("index") ?? undefined,
                                concept: params.get("concept") ?? undefined,
                                selected: selected ? { kind: selected.Kind, id: selected.ID } : undefined,
                              }}
                            />
                          ),
                        },
                      ]),
                ]}
              />
            </CardContent>
          </Card>
        }
      />
    </div>
  )
}

/**
 * The graph and the side panel: side by side on a wide window, the person
 * dragging what parts them, the width kept; stacked on a narrow one, each high
 * enough to work in, the window scrolling them.
 */
function Workspace({ graph, side }: { graph: ReactNode; side: ReactNode }) {
  const wide = useMedia("(min-width: 1024px)")
  const layout = useDefaultLayout({ id: "kcp-workspace", storage: localStorage, onlySaveAfterUserInteractions: true })
  if (!wide) {
    return (
      <div className="flex flex-col gap-3">
        <div className="h-[60svh] min-h-80">{graph}</div>
        <div className="h-[85svh] min-h-96">{side}</div>
      </div>
    )
  }
  return (
    <ResizablePanelGroup id="kcp-workspace" className="min-h-0 flex-1" defaultLayout={layout.defaultLayout} onLayoutChanged={layout.onLayoutChanged}>
      <ResizablePanel id="graph" minSize="30" className="min-w-0">
        {graph}
      </ResizablePanel>
      <ResizableHandle aria-label="拖动调整图谱和侧栏的宽度" />
      <ResizablePanel id="side" defaultSize="32" minSize={340} maxSize="65" className="min-w-0">
        {side}
      </ResizablePanel>
    </ResizablePanelGroup>
  )
}

/** Finds a node, a concept or an index by its ID or what it says, and goes to it on the graph. */
function SearchBox({ version, onNode, onConcept }: { version?: number; onNode: (id: string) => void; onConcept: (id: string) => void }) {
  const { page } = useSource()
  const [text, setText] = useState("")
  const [q, setQ] = useState("")
  const nodes = useKcpObjects({ kind: "node", version, q }, q !== "")
  const concepts = useKcpObjects({ kind: "concept", version, q }, q !== "")
  const indexes = useKcpObjects({ kind: "index", version, q }, q !== "")
  const found: Item[] = q ? [...(concepts.data?.Items ?? []), ...(indexes.data?.Items ?? []), ...(nodes.data?.Items ?? [])].slice(0, 12) : []
  const close = () => {
    setQ("")
    setText("")
  }
  const open = (it: Item) => {
    close()
    if (it.Kind === "node") onNode(it.ID)
    else if (it.Kind === "concept") onConcept(it.ID)
  }
  return (
    <form
      className="relative ml-auto"
      onSubmit={(event) => {
        event.preventDefault()
        setQ(text.trim())
      }}
    >
      <Search className="pointer-events-none absolute top-2.5 left-2.5 size-4 text-muted-foreground" />
      <Input className="w-72 pl-8" placeholder="搜索节点、概念、索引，回车" value={text} onChange={(event) => setText(event.target.value)} />
      {q && (
        <div className="absolute right-0 z-20 mt-1 w-96 rounded-md border bg-background p-1 shadow-lg">
          <div className="flex items-center justify-between px-2 py-1 text-xs text-muted-foreground">
            <span>「{q}」</span>
            <button type="button" onClick={close} aria-label="关闭">
              <X className="size-3.5" />
            </button>
          </div>
          {found.length === 0 && <p className="px-2 py-2 text-sm text-muted-foreground">没有找到。</p>}
          {found.map((it) =>
            it.Kind === "index" ? (
              <Link key={`${it.Kind}:${it.ID}`} to={objectPath(page, it.Kind, it.ID, version)} className="flex gap-2 rounded px-2 py-1.5 text-sm hover:bg-muted">
                <ResultLine item={it} />
              </Link>
            ) : (
              <button key={`${it.Kind}:${it.ID}`} type="button" className="flex w-full gap-2 rounded px-2 py-1.5 text-left text-sm hover:bg-muted" onClick={() => open(it)}>
                <ResultLine item={it} />
              </button>
            ),
          )}
        </div>
      )}
    </form>
  )
}

function ResultLine({ item }: { item: Item }) {
  return (
    <>
      <span className="w-12 shrink-0 text-xs text-muted-foreground">{kindLabels[item.Kind]}</span>
      <span className="min-w-0 flex-1 truncate">{item.Label || item.ID}</span>
      <span className="shrink-0 font-mono text-xs text-muted-foreground">{item.ID}</span>
    </>
  )
}

/** A vertex selected: what it is, the ways on from it, and the proposals that touched it. */
function VertexPanel({
  vertex: v,
  version,
  onClose,
  onAsk,
  onFocus,
  onConcept,
  onHighlight,
}: {
  vertex: Vertex
  version?: number
  onClose: () => void
  onAsk: () => void
  onFocus: (id: string) => void
  onConcept: (id: string) => void
  onHighlight: (keys: string[]) => void
}) {
  const source = useSource()
  const diff = useKcpDiff({ object: v.ID, until: recordsUntil(source, version), limit: 10 })
  const [picked, setPicked] = useState<string>()
  return (
    <div className="space-y-3 text-sm">
      <div className="flex items-start justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant="outline">{kindLabels[v.Kind as Kind]}</Badge>
          {v.NodeKind && <Badge variant="outline">{v.NodeKind}</Badge>}
          <StateBadge state={v.State} />
          {v.Verification && (
            <Badge variant={v.Verification === "refuted" ? "destructive" : "secondary"}>验证：{verifications[v.Verification] ?? v.Verification}</Badge>
          )}
        </div>
        <Button size="icon" variant="ghost" className="size-7" onClick={onClose} aria-label="回到动态">
          <X className="size-4" />
        </Button>
      </div>
      <div className="font-mono text-xs break-all text-muted-foreground">{v.ID}</div>
      <p className="leading-relaxed">{v.Label}</p>
      <div className="flex flex-col gap-2">
        <Button asChild size="sm">
          <Link to={objectPath(source.page, v.Kind, v.ID, version)}>
            <ExternalLink className="size-4" />
            {v.Kind === "node" ? "打开详情与证据链" : "打开详情"}
            {!source.readOnly && "，在那里纠正"}
          </Link>
        </Button>
        {!source.readOnly && (
          <Button size="sm" variant="outline" onClick={onAsk}>
            <Bot className="size-4" />
            问助理关于它
          </Button>
        )}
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
      </div>
      <div className="space-y-2">
        <div className="text-xs font-medium text-muted-foreground">提到它的提案</div>
        {diff.data?.Proposals.length === 0 && <Empty>没有提案提到它。</Empty>}
        {diff.data?.Proposals.map((p) => (
          <ProposalEntry
            key={p.Request.ID}
            proposal={p}
            picked={picked === p.Request.ID}
            onPick={() => {
              const again = picked === p.Request.ID
              setPicked(again ? undefined : p.Request.ID)
              onHighlight(again ? [] : touched(p.Changes))
            }}
          />
        ))}
      </div>
    </div>
  )
}
