import type { ReactNode } from "react"

import { Badge } from "@/components/ui/badge"
import type { RelationTrace, Trace, TracedEvidence, TracedSource } from "@/features/kcp/api"
import { stateLabel } from "@/features/kcp/labels"
import { Empty, ObjectLink, StateBadge } from "@/features/kcp/parts"

// The evidence chain, layer by layer: the semantic conclusion, the work and
// the candidates it comes from, the evidence linked to it, and the field of
// the source each was read from, at which version.

const stances: Record<string, string> = { supports: "支持", contradicts: "反驳" }
const degrees: Record<string, string> = { strong: "强", partial: "部分", weak: "弱" }
const validities: Record<string, string> = { valid: "有效", pending: "待重新验证", inapplicable: "不再适用" }
const verifications: Record<string, string> = { verified: "成立", refuted: "被反驳", unverified: "未验证", "": "未验证" }
const nodeKinds: Record<string, string> = { fact: "Fact", entity: "Entity", claim: "Claim", synthesis: "Synthesis" }

/** A node traced back to the knowledge production layer. */
export function NodeTrace({ trace, version, depth = 0 }: { trace: Trace; version?: number; depth?: number }) {
  const node = trace.Node
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <Badge variant="outline">{nodeKinds[node.Kind] ?? node.Kind}</Badge>
        <ObjectLink kind="node" id={node.ID} version={version} />
        <span>{node.Statement}</span>
        <StateBadge state={node.State} />
        <Badge variant={node.Verification === "refuted" ? "destructive" : "secondary"}>
          验证：{verifications[node.Verification ?? ""] ?? node.Verification}
        </Badge>
      </div>
      {(trace.Merged ?? []).length > 0 && (
        <p className="text-sm">
          <span className="text-muted-foreground">归并进来的节点：</span>
          {(trace.Merged ?? []).map((n) => (
            <span key={n.ID} className="mr-3">
              <ObjectLink kind="node" id={n.ID} version={version} /> {n.Statement}
            </span>
          ))}
        </p>
      )}
      <Section title="来源：Work 与候选节点">
        {(trace.Sources ?? []).length === 0 ? (
          <Empty>{node.Kind === "synthesis" ? "综合结论不直接来自候选节点，见下面所依据的节点。" : "没有来源。"}</Empty>
        ) : (
          (trace.Sources ?? []).map((s) => <SourceView key={`${s.Work}/${s.Candidate.ID}`} source={s} />)
        )}
      </Section>
      <Section title="证据">
        <EvidenceList evidence={trace.Evidence} version={version} />
      </Section>
      {(trace.DerivedFrom ?? []).length > 0 && (
        <Section title="所依据的节点">
          {(trace.DerivedFrom ?? []).map((t) => (
            <details key={t.Node.ID} open={depth < 1} className="rounded-md border p-3">
              <summary className="cursor-pointer text-sm">
                {t.Node.ID} · {t.Node.Statement}
              </summary>
              <div className="mt-3">
                <NodeTrace trace={t} version={version} depth={depth + 1} />
              </div>
            </details>
          ))}
        </Section>
      )}
    </div>
  )
}

/** A relation traced to its evidence and its two ends. */
export function RelationTraceView({ trace, version }: { trace: RelationTrace; version?: number }) {
  return (
    <div className="space-y-4">
      <Section title="关系的证据">
        <EvidenceList evidence={trace.Evidence} version={version} />
      </Section>
      <div className="grid gap-4 lg:grid-cols-2">
        <div className="rounded-md border p-3">
          <div className="mb-2 text-xs font-medium text-muted-foreground">起点</div>
          <NodeTrace trace={trace.From} version={version} depth={1} />
        </div>
        <div className="rounded-md border p-3">
          <div className="mb-2 text-xs font-medium text-muted-foreground">终点</div>
          <NodeTrace trace={trace.To} version={version} depth={1} />
        </div>
      </div>
    </div>
  )
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="space-y-2">
      <div className="text-xs font-medium tracking-wide text-muted-foreground">{title}</div>
      {children}
    </div>
  )
}

function SourceView({ source }: { source: TracedSource }) {
  const c = source.Candidate
  return (
    <div className="rounded-md border bg-muted/20 p-3 text-sm">
      <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
        <span>
          Work <span className="font-mono text-foreground">{source.Work}</span>
        </span>
        <span>Worker {source.Worker}</span>
        <span>任务 {source.Task}</span>
        <span>
          候选 <span className="font-mono text-foreground">{c.ID}</span>（{nodeKinds[c.Kind] ?? c.Kind}）
        </span>
      </div>
      <div className="mt-1">{c.Statement}</div>
      {c.Uncertainty && <div className="mt-1 text-xs text-muted-foreground">不确定性：{c.Uncertainty}</div>}
      {(c.Fields ?? []).length > 0 && (
        <div className="mt-2 flex flex-wrap gap-2">
          {(c.Fields ?? []).map((f) => (
            <Badge key={`${f.Source}.${f.Name}`} variant="outline" className="h-auto max-w-full font-mono break-all whitespace-normal">
              {f.Source}.{f.Name}
              {f.Locator && ` @ ${f.Locator}`} · {f.Version}
            </Badge>
          ))}
        </div>
      )}
    </div>
  )
}

function EvidenceList({ evidence, version }: { evidence: TracedEvidence[] | null; version?: number }) {
  if (!evidence || evidence.length === 0) return <Empty>没有关联的证据。</Empty>
  return (
    <div className="space-y-2">
      {evidence.map(({ Link: link, Evidence: e, Field: f }) => (
        <div key={link.ID} className="rounded-md border p-3 text-sm">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant={link.Stance === "contradicts" ? "destructive" : "default"}>
              {stances[link.Stance] ?? link.Stance}
              {link.Degree && ` · ${degrees[link.Degree] ?? link.Degree}`}
            </Badge>
            <ObjectLink kind="evidence" id={e.ID} version={version} />
            <span className="text-muted-foreground">关联</span>
            <ObjectLink kind="evidence_link" id={link.ID} version={version} />
            {link.Node && (
              <>
                <span className="text-muted-foreground">→</span>
                <ObjectLink kind="node" id={link.Node} version={version} />
              </>
            )}
            {link.State !== "active" && <Badge variant="destructive">关联{stateLabel(link.State)}</Badge>}
            <Badge variant={e.Validity === "valid" ? "secondary" : "destructive"}>证据{validities[e.Validity] ?? e.Validity}</Badge>
            {e.Access === "unavailable" && <Badge variant="destructive">来源版本已不可读</Badge>}
          </div>
          <div className="mt-2 grid gap-1 text-xs sm:grid-cols-2">
            <span>
              <span className="text-muted-foreground">字段 </span>
              <span className="font-mono">
                {f.Source}.{f.Name}
              </span>
              （{f.Type}）
            </span>
            <span>
              <span className="text-muted-foreground">位置 </span>
              <span className="font-mono">{e.Location || f.Locator || "—"}</span>
            </span>
            <span>
              <span className="text-muted-foreground">读取时的来源版本 </span>
              <span className="font-mono">{e.SourceVersion}</span>
            </span>
            {e.SourceNow && (
              <span>
                <span className="text-muted-foreground">来源现在的版本 </span>
                <span className="font-mono">{e.SourceNow}</span>
              </span>
            )}
            <span>
              <span className="text-muted-foreground">来自 </span>
              <span className="font-mono">
                {e.Source.Work}/{e.Source.Candidate}
              </span>
            </span>
          </div>
          {e.Quote && <blockquote className="mt-2 border-l-2 pl-2 text-xs">{e.Quote}</blockquote>}
          {e.Hash && <div className="mt-1 font-mono text-xs text-muted-foreground">哈希 {e.Hash}</div>}
        </div>
      ))}
    </div>
  )
}
