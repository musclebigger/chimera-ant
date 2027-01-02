import { Pencil } from "lucide-react"
import { useEffect, useRef, useState } from "react"
import { Link, useNavigate, useParams, useSearchParams } from "react-router"

import { Loading, LoadError } from "@/components/query-state"
import { Button } from "@/components/ui/button"
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { type Detail, type GraphQuery, type Item, type Kind, type Unresolved, useKcpDiff, useKcpGraph, useKcpObject } from "@/features/kcp/api"
import { CorrectionDialog } from "@/features/kcp/correction-dialog"
import { NodeTrace, RelationTraceView } from "@/features/kcp/evidence-chain"
import { GraphView } from "@/features/kcp/graph-view"
import { newID } from "@/features/kcp/id"
import { kindLabels } from "@/features/kcp/labels"
import { ChangeView, Empty, KindBadge, ObjectFields, ObjectLink, StateBadge } from "@/features/kcp/parts"
import { usePerson } from "@/features/kcp/person"
import { ProposalEntry } from "@/features/kcp/records"
import { recordsUntil, useSource } from "@/features/kcp/source"
import { useTrace } from "@/features/kcp/trace"
import { atVersion, objectPath, useVersion } from "@/features/kcp/version"

/** An object at the version read, and what it takes to judge it. */
export function ObjectPage() {
  const { kind } = useParams() as { kind: Kind }
  const [params] = useSearchParams()
  const id = params.get("id") ?? ""
  const version = useVersion()
  const detail = useKcpObject(kind, id, version)
  useObserved(kind, id, detail.data?.Version)

  if (detail.isPending) return <Loading />
  if (detail.isError) return <LoadError error={detail.error} />
  // A view of its own for each object and version chosen: a dialog opened on
  // one does not stay open on another, nor on a version read only.
  return <DetailView key={JSON.stringify([kind, id, version])} detail={detail.data} version={version} />
}

/** Records that the person looked at the object at the version: once in a page load, however often it is shown. */
function useObserved(kind: Kind, id: string, version: number | undefined) {
  const person = usePerson()
  const record = useTrace()
  useEffect(() => {
    if (version === undefined || !person) return
    record({ id: JSON.stringify(["observed", person, kind, id, version, sessionID]), kind: "observed", target: { kind, id, version } })
  }, [record, person, kind, id, version])
}

/** The page load observations belong to. */
const sessionID = newID()

function DetailView({ detail: d, version }: { detail: Detail; version?: number }) {
  const person = usePerson()
  const record = useTrace()
  const { page, readOnly } = useSource()
  const historical = version !== undefined
  // Revoking a correction starts here, from the corrections page: the person
  // sees the object as it is now, and the revocation is made against that.
  const [params, setParams] = useSearchParams()
  const revokes = historical || readOnly ? "" : (params.get("revoke") ?? "")
  const [correcting, setCorrecting] = useState(!!revokes)
  const close = () => {
    setCorrecting(false)
    if (params.has("revoke")) {
      const next = new URLSearchParams(params)
      next.delete("revoke")
      next.delete("type")
      setParams(next, { replace: true })
    }
  }
  // Who has unfolded the evidence chain of which object at which version:
  // each once.
  const investigated = useRef(new Set<string>())
  const investigate = (open: boolean) => {
    const done = `${person}:${d.Kind}:${d.ID}:${d.Version}`
    if (!open || !person || investigated.current.has(done)) return
    investigated.current.add(done)
    record({ kind: "investigated", target: { kind: d.Kind, id: d.ID, version: d.Version }, context: [{ kind: "trace", id: d.ID, version: d.Version }] })
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <KindBadge kind={d.Kind} />
            <span className="font-mono text-lg font-semibold break-all">{d.ID}</span>
            <StateBadge state={d.State} />
          </div>
          <p className="text-sm">{d.Label}</p>
          <p className="text-xs text-muted-foreground">读自版本 v{d.Version}</p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button asChild variant="outline" size="sm">
            <Link to={atVersion(inGraph(page, d.Kind, d.ID), version)}>在图谱中看它</Link>
          </Button>
          {!readOnly && (
            <Button
              size="sm"
              disabled={historical || !person}
              title={historical ? "历史版本只读：回到当前版本再纠正" : !person ? "先在右上角填上你的名字" : undefined}
              onClick={() => setCorrecting(true)}
            >
              <Pencil className="size-4" />
              纠正
            </Button>
          )}
        </div>
      </div>
      {correcting && (
        <CorrectionDialog
          target={{ Kind: d.Kind, ID: d.ID }}
          base={d.Version}
          revokes={revokes}
          type={revokes ? (params.get("type") ?? undefined) : undefined}
          onClose={close}
        />
      )}

      {d.Trace && (
        <Card>
          <CardHeader>
            <CardTitle>证据链</CardTitle>
            <CardDescription>语义结论 → Work 与候选节点 → 证据 → 来源字段与版本。</CardDescription>
          </CardHeader>
          <CardContent>
            <details onToggle={(event) => investigate(event.currentTarget.open)}>
              <summary className="cursor-pointer text-sm text-primary">展开证据链</summary>
              <div className="mt-3">
                <NodeTrace trace={d.Trace} version={version} />
              </div>
            </details>
          </CardContent>
        </Card>
      )}
      {d.RelationTrace && (
        <Card>
          <CardHeader>
            <CardTitle>证据链</CardTitle>
            <CardDescription>关系的证据，以及两端节点各自的来源。</CardDescription>
          </CardHeader>
          <CardContent>
            <details onToggle={(event) => investigate(event.currentTarget.open)}>
              <summary className="cursor-pointer text-sm text-primary">展开证据链</summary>
              <div className="mt-3">
                <RelationTraceView trace={d.RelationTrace} version={version} />
              </div>
            </details>
          </CardContent>
        </Card>
      )}

      {d.Organization && (
        <Card>
          <CardHeader>
            <CardTitle>组织状态</CardTitle>
            <CardDescription>它和它下面的索引组织的不同节点、其中未分类的，以及开着的未解决项，按稳定 ID 去重。</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3 text-sm">
            <div className="flex flex-wrap gap-6">
              <span>节点 {d.Organization.Stats.Nodes}</span>
              <span>未分类 {d.Organization.Stats.Unclassified}</span>
              <span>未解决 {d.Organization.Stats.Open}</span>
            </div>
            <UnresolvedList title="这个索引上的未解决项" items={d.Organization.Unresolved} version={version} />
          </CardContent>
        </Card>
      )}

      <LocalGraph detail={d} version={version} />
      {d.Relations && d.Relations.length > 0 && (
        <ItemsCard title="关系" description="以它为一端的关系。" items={d.Relations} version={version} />
      )}
      {d.Members && d.Members.length > 0 && (
        <ItemsCard title="组织在它下面的" description={membersOf[d.Kind]} items={d.Members} version={version} />
      )}
      {d.Links && d.Links.length > 0 && (
        <ItemsCard
          title="这条证据关联到的"
          description="同一条证据可以支持一个对象、反驳另一个。"
          items={d.Links.map((l) => ({
            ...l.To,
            Label: `${l.Link.State === "active" ? "" : "（关联已失效）"}${l.Link.Stance === "contradicts" ? "反驳" : "支持"} · ${l.To.Label}`,
            State: l.Link.State === "active" ? l.To.State : l.Link.State,
          }))}
          version={version}
        />
      )}
      {d.Recheck && (
        <Card>
          <CardHeader>
            <CardTitle>复核记录</CardTitle>
            <CardDescription>依据变化后列为待复核，由 Semantic Agents 旁路判断是否仍然成立，不需要人操作；对象本身不变。</CardDescription>
          </CardHeader>
          <CardContent>
            <ObjectFields kind="recheck" object={d.Recheck as unknown as Record<string, unknown>} version={version} />
          </CardContent>
        </Card>
      )}

      <Card>
        <CardHeader>
          <CardTitle>字段</CardTitle>
          <CardDescription>Knowledge Runtime 保存的样子。</CardDescription>
        </CardHeader>
        <CardContent>
          <ObjectFields kind={d.Kind} object={d.Object} version={version} />
        </CardContent>
      </Card>

      <Proposals id={d.ID} version={version} />
      <Card>
        <CardHeader>
          <CardTitle>历史</CardTitle>
          <CardDescription>到这个版本为止它的每次变化，变化前后由 Knowledge Runtime 比对生成。</CardDescription>
        </CardHeader>
        <CardContent className="space-y-2">
          {d.History.length === 0 ? (
            <Empty>变更日志里没有它的变化。</Empty>
          ) : (
            d.History.toReversed().map((c) => (
              <ChangeView key={c.ID} change={c} />
            ))
          )}
        </CardContent>
      </Card>
    </div>
  )
}

/** The part of the graph around the object: a node's neighbours, or what a domain, a concept or an index takes in. */
function LocalGraph({ detail: d, version }: { detail: Detail; version?: number }) {
  const navigate = useNavigate()
  const { page } = useSource()
  const scoped = { domain: "domain", concept: "concept", index: "index" } as const
  const query: GraphQuery | undefined =
    d.Kind === "node" ? { version: d.Version, focus: d.ID } : d.Kind in scoped ? { version: d.Version, [scoped[d.Kind as keyof typeof scoped]]: d.ID } : undefined
  const graph = useKcpGraph(query ?? {}, !!query)
  if (!query || !graph.data || graph.data.Vertices.length === 0) return null
  const whole = inGraph(page, d.Kind, d.ID)
  return (
    <Card>
      <CardHeader>
        <CardTitle>知识图谱</CardTitle>
        <CardDescription>{d.Kind === "node" ? "它和一步之内的节点、它们的概念。点一个节点打开它。" : "它范围里的节点和它们的概念。点一个节点打开它。"}</CardDescription>
        <CardAction>
          <Button asChild size="sm" variant="outline">
            <Link to={atVersion(whole, version)}>在图谱页展开</Link>
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-2">
        <GraphView
          graph={graph.data}
          focus={d.Kind === "node" ? `node:${d.ID}` : undefined}
          className="h-96"
          legend={false}
          onSelect={(v) => v && v.Key !== `${d.Kind}:${d.ID}` && navigate(objectPath(page, v.Kind, v.ID, version))}
        />
        {graph.data.Truncated && (
          <p className="text-xs text-amber-700">节点太多，只画了一部分：在图谱页缩小范围，或从一个节点展开。</p>
        )}
      </CardContent>
    </Card>
  )
}

/** Where on the graph an object of kind is seen: around a node, or the scope a domain, a concept or an index is. */
function inGraph(page: string, kind: Kind, id: string): string {
  if (kind === "node") return `${page}?${new URLSearchParams({ focus: id })}`
  if (kind === "domain" || kind === "concept" || kind === "index") return `${page}?${new URLSearchParams({ [kind]: id })}`
  return page
}

/** The proposals that touched the object or named it, latest first, with what came of them. */
function Proposals({ id, version }: { id: string; version?: number }) {
  const diff = useKcpDiff({ object: id, until: recordsUntil(useSource(), version), limit: 20 })
  const [open, setOpen] = useState<string>()
  if (!diff.data || diff.data.Proposals.length === 0) return null
  return (
    <Card>
      <CardHeader>
        <CardTitle>提到它的提案</CardTitle>
        <CardDescription>改过它或在操作里点名它的变更请求，包括无变化和被拒的，最新的在前。</CardDescription>
      </CardHeader>
      <CardContent className="space-y-2">
        {diff.data.Proposals.map((p) => (
          <ProposalEntry
            key={p.Request.ID}
            proposal={p}
            picked={open === p.Request.ID}
            onPick={() => setOpen(open === p.Request.ID ? undefined : p.Request.ID)}
          />
        ))}
      </CardContent>
    </Card>
  )
}

const membersOf: Partial<Record<Kind, string>> = {
  domain: "这个语义域的概念和根索引。",
  concept: "归在这个概念下的节点。",
  index: "它的子索引和它组织的节点。",
}

function ItemsCard({ title, description, items, version }: { title: string; description?: string; items: Item[]; version?: number }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        {description && <CardDescription>{description}</CardDescription>}
      </CardHeader>
      <CardContent className="space-y-1.5 text-sm">
        {items.map((it) => (
          <div key={`${it.Kind}:${it.ID}`} className="flex flex-wrap items-center gap-2">
            <span className="w-16 shrink-0 text-xs text-muted-foreground">{kindLabels[it.Kind]}</span>
            <ObjectLink kind={it.Kind} id={it.ID} version={version} />
            <span className="min-w-0 flex-1">{it.Label}</span>
            <StateBadge state={it.State} />
          </div>
        ))}
      </CardContent>
    </Card>
  )
}

function UnresolvedList({ title, items, version }: { title: string; items: Unresolved[] | null; version?: number }) {
  if (!items || items.length === 0) return <Empty>没有未解决项。</Empty>
  return (
    <div className="space-y-1.5">
      <div className="text-xs text-muted-foreground">{title}</div>
      {items.map((u) => (
        <div key={u.ID} className="flex flex-wrap items-center gap-2">
          <ObjectLink kind="unresolved" id={u.ID} version={version} />
          <span className="text-xs text-muted-foreground">{u.Kind}</span>
          <span className="min-w-0 flex-1">{u.Note}</span>
          <StateBadge state={u.State} />
        </div>
      ))}
    </div>
  )
}
