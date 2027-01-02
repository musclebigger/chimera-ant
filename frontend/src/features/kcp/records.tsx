import type { ReactNode } from "react"
import { Link } from "react-router"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import type { CorrectionRecord, Proposal, RunRecord } from "@/features/kcp/api"
import {
  correctionStatusLabels,
  correctionTypeLabels,
  exitReasonLabels,
  kindLabels,
  requestKindLabels,
  roleLabel,
  runStateLabels,
} from "@/features/kcp/labels"
import { ChangeView, ObjectLink, StatusBadge } from "@/features/kcp/parts"
import { usePerson } from "@/features/kcp/person"
import { useSource } from "@/features/kcp/source"
import { revokePath } from "@/features/kcp/version"
import { formatTime } from "@/lib/format"
import { cn } from "@/lib/utils"

// The records the side panel lists beside the graph: proposals with what came
// of them, people's corrections and Semantic Runs. Picking one brings forward
// on the graph what it touched.

/** A record in the side panel: a line to pick, and what it says unfolded. */
function Entry({ picked, onPick, head, children }: { picked: boolean; onPick: () => void; head: ReactNode; children: ReactNode }) {
  return (
    <details open={picked} className={cn("rounded-md border text-sm", picked && "border-amber-400 bg-amber-50/40")}>
      <summary
        className="cursor-pointer list-none px-3 py-2"
        onClick={(event) => {
          event.preventDefault()
          onPick()
        }}
      >
        {head}
      </summary>
      <div className="space-y-2 border-t px-3 py-2">{children}</div>
    </details>
  )
}

/** A proposal, by the Semantic Agents or a person, and what came of it. */
export function ProposalEntry({ proposal: { Request: r, Changes: changes }, picked, onPick }: { proposal: Proposal; picked: boolean; onPick: () => void }) {
  return (
    <Entry
      picked={picked}
      onPick={onPick}
      head={
        <>
          <div className="flex flex-wrap items-center gap-1.5">
            <StatusBadge status={r.Status} />
            <Badge variant="outline">{r.Correction ? `${correctionTypeLabels[r.Correction.Type] ?? r.Correction.Type}纠正` : (requestKindLabels[r.Kind] ?? r.Kind)}</Badge>
            <span className="font-medium">v{r.Version}</span>
            <span className="text-xs text-muted-foreground">{(changes ?? []).length} 个变化</span>
            <span className="ml-auto text-xs text-muted-foreground">{formatTime(r.Submitted)}</span>
          </div>
          <p className="mt-1 line-clamp-2">{r.Reason || <span className="text-muted-foreground">没有写理由</span>}</p>
        </>
      }
    >
      <p className="text-xs text-muted-foreground">
        {roleLabel(r.Caller.Role)} {r.Caller.Name} · 基于 v{r.Base}
        {r.Run && ` · ${r.Run}`}
      </p>
      {r.Evidence && r.Evidence.length > 0 && <p className="text-xs text-muted-foreground">依据：{r.Evidence.join("，")}</p>}
      {r.Result && (
        <p className={cn("text-xs", r.Status === "rejected" || r.Status === "failed" ? "text-destructive" : "text-muted-foreground")}>
          {r.Conflicted ? "冲突：" : ""}
          {r.Result}
        </p>
      )}
      <details>
        <summary className="cursor-pointer text-xs text-muted-foreground">提出的 {(r.Ops ?? []).length} 个操作</summary>
        <div className="mt-1 space-y-1">
          {(r.Ops ?? []).map((op, i) => (
            <div key={i} className="rounded bg-muted/50 p-1.5 font-mono text-xs break-all">
              <span className="font-semibold">{op.Verb}</span> {JSON.stringify(op.Op)}
            </div>
          ))}
        </div>
      </details>
      {(changes ?? []).length === 0 ? (
        <p className="text-xs text-muted-foreground">没有实际变化。</p>
      ) : (
        (changes ?? []).map((c) => <ChangeView key={c.ID} change={c} />)
      )}
    </Entry>
  )
}

/** A person's correction, from its formal record; one in effect can be taken back on its object's page. */
export function CorrectionEntry({ record: c, picked, onPick }: { record: CorrectionRecord; picked: boolean; onPick: () => void }) {
  const person = usePerson()
  const source = useSource()
  const bad = c.Status === "conflict" || c.Status === "refused" || c.Status === "failed"
  return (
    <Entry
      picked={picked}
      onPick={onPick}
      head={
        <>
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge variant={bad ? "destructive" : c.Status === "effective" ? "default" : "secondary"}>{correctionStatusLabels[c.Status] ?? c.Status}</Badge>
            <Badge variant="outline">{correctionTypeLabels[c.Type] ?? (c.Type || "不按纠正契约")}</Badge>
            <span className="text-xs text-muted-foreground">{c.Actor.Name}</span>
            <span className="ml-auto text-xs text-muted-foreground">v{c.Base}{c.Status === "effective" || c.Status === "revoked" ? ` → v${c.Result}` : ""}</span>
          </div>
          <p className="mt-1 line-clamp-2">{c.Reason}</p>
        </>
      }
    >
      {c.Target.ID && (
        <p className="text-xs">
          {kindLabels[c.Target.Kind] ?? c.Target.Kind} <ObjectLink kind={c.Target.Kind} id={c.Target.ID} />
        </p>
      )}
      {c.Revokes && <p className="text-xs text-muted-foreground">撤销了 {c.Revokes}</p>}
      {c.RevokedBy && <p className="text-xs text-muted-foreground">被 {c.RevokedBy} 撤销</p>}
      {c.Detail && <p className="text-xs text-destructive">{c.Detail}</p>}
      {(c.Changes ?? []).map((ch) => (
        <ChangeView key={ch.ID} change={ch} />
      ))}
      {c.Status === "effective" && c.Type && person && !source.readOnly && (
        <Button asChild size="sm" variant="outline">
          <Link to={revokePath(source.page, c.Target.Kind, c.Target.ID, c.ID, c.Type)}>在对象页撤销这次纠正</Link>
        </Button>
      )}
    </Entry>
  )
}

/** A Semantic Run: how it went and why it ended. Observed only: the panel moves no run on. */
export function RunEntry({ run: r, picked, onPick }: { run: RunRecord; picked: boolean; onPick: () => void }) {
  return (
    <Entry
      picked={picked}
      onPick={onPick}
      head={
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge variant={r.State === "forced" ? "destructive" : r.State === "running" ? "default" : "secondary"}>{runStateLabels[r.State] ?? r.State}</Badge>
          <span className="min-w-0 truncate font-mono text-xs">{r.ID}</span>
          <span className="ml-auto text-xs text-muted-foreground">{formatTime(r.Started)}</span>
        </div>
      }
    >
      <p className="text-xs text-muted-foreground">
        {(r.Layers ?? []).length} 层
        {r.Exit.Reason && ` · ${exitReasonLabels[r.Exit.Reason] ?? r.Exit.Reason}`}
        {r.Exit.Detail && `：${r.Exit.Detail}`}
      </p>
      <p className="text-xs text-muted-foreground">它改过的对象已在图上标出；它的每个提案在「变更」里按这个 Run 列出。</p>
    </Entry>
  )
}
