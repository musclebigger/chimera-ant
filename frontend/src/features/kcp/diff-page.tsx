import { useSearchParams } from "react-router"

import { Loading, LoadError } from "@/components/query-state"
import { Badge } from "@/components/ui/badge"
import { Card, CardContent, CardHeader } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { type DiffQuery, type Proposal, useKcpDiff, useKcpRuns } from "@/features/kcp/api"
import { anyValue, asValue, fromValue } from "@/features/kcp/choice"
import { browsed, changeLabels, correctionTypeLabels, kindLabels, requestKindLabels, roleLabel, statusLabels } from "@/features/kcp/labels"
import { ChangeView, Empty, ObjectLink, StatusBadge } from "@/features/kcp/parts"
import { parseVersion } from "@/features/kcp/version"
import { formatTime } from "@/lib/format"
import { cn } from "@/lib/utils"

const pageSize = 50

/**
 * Semantic Diff, the way in to what changed: every proposal, latest first,
 * with what it asked for and why, what came of it, and the changes it made,
 * before and after. Proposals that changed nothing are shown too.
 */
export function DiffPage() {
  const [params, setParams] = useSearchParams()
  const runs = useKcpRuns()
  const q: DiffQuery = {
    run: params.get("run") ?? undefined,
    status: params.get("status") ?? undefined,
    kind: params.get("kind") ?? undefined,
    object: params.get("object") ?? undefined,
    type: params.get("type") ?? undefined,
    from: parseVersion(params.get("from")),
    until: parseVersion(params.get("until")),
    limit: Number(params.get("limit")) || pageSize,
  }
  const diff = useKcpDiff(q)

  const set = (name: string, value: string | undefined) => {
    const next = new URLSearchParams(params)
    if (value) next.set(name, value)
    else next.delete(name)
    next.delete("limit")
    setParams(next, { replace: true })
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <Choice
          label="Semantic Run"
          value={q.run}
          options={(runs.data ?? []).map((r) => [r.ID, r.ID])}
          onChange={(v) => set("run", v)}
        />
        <Choice label="结果" value={q.status} options={Object.entries(statusLabels)} onChange={(v) => set("status", v)} />
        <Choice label="对象种类" value={q.kind} options={browsed.map((k) => [k, kindLabels[k]])} onChange={(v) => set("kind", v)} />
        <Choice label="变化类型" value={q.type} options={Object.entries(changeLabels)} onChange={(v) => set("type", v)} />
        <TextFilter placeholder="对象 ID" value={q.object} onChange={(v) => set("object", v)} exact />
        <TextFilter placeholder="从版本" value={params.get("from") ?? undefined} onChange={(v) => set("from", v)} narrow />
        <TextFilter placeholder="到版本" value={params.get("until") ?? undefined} onChange={(v) => set("until", v)} narrow />
      </div>
      {q.object && q.kind && <p className="text-xs text-muted-foreground">同时按种类筛选时，只看实际改动了这个对象的提案；只按对象 ID 筛选时，操作里点名它而没有改动的提案也在内。</p>}
      {diff.isPending ? (
        <Loading />
      ) : diff.isError ? (
        <LoadError error={diff.error} />
      ) : diff.data.Proposals.length === 0 ? (
        <Empty>没有符合条件的提案。</Empty>
      ) : (
        <div className={cn("space-y-3", diff.isPlaceholderData && "opacity-60")}>
          <p className="text-xs text-muted-foreground">读自版本 v{diff.data.Version}，最新的在前。</p>
          {diff.data.Proposals.map((p) => (
            <ProposalCard key={p.Request.ID} proposal={p} />
          ))}
          {diff.data.More && (
            <button
              type="button"
              className="w-full rounded-md border border-dashed py-2 text-sm text-primary hover:bg-muted/50"
              onClick={() => {
                const next = new URLSearchParams(params)
                next.set("limit", String((q.limit ?? pageSize) + pageSize))
                setParams(next, { replace: true })
              }}
            >
              再看更早的 {pageSize} 个
            </button>
          )}
        </div>
      )}
    </div>
  )
}

function ProposalCard({ proposal: { Request: r, Changes: changes } }: { proposal: Proposal }) {
  return (
    <Card>
      <CardHeader className="space-y-2 pb-3">
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <StatusBadge status={r.Status} />
          <Badge variant="outline">{requestKindLabels[r.Kind] ?? r.Kind}</Badge>
          {r.Correction && (
            <Badge variant="outline">
              {correctionTypeLabels[r.Correction.Type] ?? r.Correction.Type}纠正 ·{" "}
              <ObjectLink kind={r.Correction.Target.Kind} id={r.Correction.Target.ID} />
            </Badge>
          )}
          <span className="font-medium">v{r.Version}</span>
          <span className="text-muted-foreground">基于 v{r.Base}</span>
          <span className="text-muted-foreground">
            {roleLabel(r.Caller.Role)} {r.Caller.Name}
          </span>
          {r.Run && <span className="font-mono text-xs text-muted-foreground">{r.Run}</span>}
          <span className="ml-auto text-xs text-muted-foreground">{formatTime(r.Submitted)}</span>
        </div>
        <p className="text-sm">{r.Reason || <span className="text-muted-foreground">没有写理由</span>}</p>
        {r.Evidence && r.Evidence.length > 0 && <p className="text-xs text-muted-foreground">依据：{r.Evidence.join("，")}</p>}
        {r.Result && (
          <p className={cn("text-xs", r.Status === "rejected" || r.Status === "failed" ? "text-destructive" : "text-muted-foreground")}>
            {r.Conflicted ? "冲突：" : ""}
            {r.Result}
          </p>
        )}
      </CardHeader>
      <CardContent className="space-y-2">
        <details>
          <summary className="cursor-pointer text-xs text-muted-foreground">提出的 {(r.Ops ?? []).length} 个操作</summary>
          <div className="mt-2 space-y-1">
            {(r.Ops ?? []).map((op, i) => (
              <div key={i} className="rounded bg-muted/50 p-2 font-mono text-xs">
                <span className="font-semibold">{op.Verb}</span> {JSON.stringify(op.Op)}
              </div>
            ))}
          </div>
        </details>
        {(changes ?? []).length === 0 ? (
          <p className="text-xs text-muted-foreground">没有实际变化。</p>
        ) : (
          <div className="space-y-1.5">
            <div className="text-xs text-muted-foreground">实际变化 {(changes ?? []).length} 个</div>
            {(changes ?? []).map((c) => (
              <ChangeView key={c.ID} change={c} open={(changes ?? []).length <= 3} />
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  )
}

function Choice({ label, value, options, onChange }: { label: string; value?: string; options: [string, string][]; onChange: (v?: string) => void }) {
  return (
    <Select value={value === undefined ? anyValue : asValue(value)} onValueChange={(v) => onChange(fromValue(v))}>
      <SelectTrigger className="w-40">
        <SelectValue placeholder={label} />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={anyValue}>所有{label}</SelectItem>
        {options.map(([v, text]) => (
          <SelectItem key={v} value={asValue(v)}>
            {text}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

/** A filter typed in; exact keeps the text as typed, spaces and all, as an object's ID is. */
function TextFilter({
  placeholder,
  value,
  onChange,
  narrow,
  exact,
}: {
  placeholder: string
  value?: string
  onChange: (v?: string) => void
  narrow?: boolean
  exact?: boolean
}) {
  const read = (text: string) => (exact ? text : text.trim()) || undefined
  return (
    <Input
      key={value}
      className={narrow ? "w-24" : "w-44"}
      placeholder={placeholder}
      defaultValue={value ?? ""}
      onKeyDown={(event) => event.key === "Enter" && onChange(read(event.currentTarget.value))}
      onBlur={(event) => onChange(read(event.currentTarget.value))}
    />
  )
}
