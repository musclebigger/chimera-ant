import type { ReactNode } from "react"
import { Link } from "react-router"

import { Badge } from "@/components/ui/badge"
import type { Change, Kind, SemanticObject } from "@/features/kcp/api"
import { attentionStates, changeLabels, kindLabels, references, stateLabel, statusLabels } from "@/features/kcp/labels"
import { useSource } from "@/features/kcp/source"
import { objectPath } from "@/features/kcp/version"
import { DiffLines } from "@/features/runs/changes-view"
import { formatTime } from "@/lib/format"

/** A link to an object in the panel, at the version being read. */
export function ObjectLink({ kind, id, version, label }: { kind: Kind; id: string; version?: number; label?: string }) {
  const { page } = useSource()
  return (
    <Link to={objectPath(page, kind, id, version)} className="font-mono text-primary underline-offset-2 hover:underline">
      {label ?? id}
    </Link>
  )
}

export function KindBadge({ kind }: { kind: Kind }) {
  return <Badge variant="outline">{kindLabels[kind] ?? kind}</Badge>
}

export function StateBadge({ state }: { state: string }) {
  return <Badge variant={attentionStates.has(state) ? "destructive" : "secondary"}>{stateLabel(state)}</Badge>
}

export function StatusBadge({ status }: { status: string }) {
  const variant = status === "committed" ? "default" : status === "no_op" ? "secondary" : "destructive"
  return <Badge variant={variant}>{statusLabels[status] ?? status}</Badge>
}

/** An object's fields as Knowledge Runtime keeps them; those naming other objects link to them. */
export function ObjectFields({ kind, object, version }: { kind: Kind; object: SemanticObject; version?: number }) {
  const refs = references[kind] ?? {}
  return (
    <dl className="grid grid-cols-[10rem_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
      {Object.entries(object).map(([name, value]) => (
        <div key={name} className="contents">
          <dt className="text-muted-foreground">{name}</dt>
          <dd className="min-w-0 break-words">
            <FieldValue value={value} refKind={refs[name]} version={version} />
          </dd>
        </div>
      ))}
    </dl>
  )
}

function FieldValue({ value, refKind, version }: { value: unknown; refKind?: Kind; version?: number }) {
  if (refKind && typeof value === "string" && value !== "") {
    return <ObjectLink kind={refKind} id={value} version={version} />
  }
  if (refKind && Array.isArray(value) && value.every((v) => typeof v === "string")) {
    return (
      <span className="flex flex-wrap gap-x-3 gap-y-1">
        {value.map((id) => (
          <ObjectLink key={id} kind={refKind} id={id} version={version} />
        ))}
      </span>
    )
  }
  if (isStamp(value)) {
    return (
      <span>
        {formatTime(value.At)} · {value.By.Name || value.By.Role}
      </span>
    )
  }
  if (value !== null && typeof value === "object") {
    return <pre className="overflow-x-auto rounded bg-muted/50 p-2 font-mono text-xs">{JSON.stringify(value, null, 2)}</pre>
  }
  return <span>{String(value)}</span>
}

function isStamp(value: unknown): value is { At: string; By: { Role: string; Name: string } } {
  if (value === null || typeof value !== "object") return false
  const v = value as Record<string, unknown>
  return Object.keys(v).length === 2 && typeof v.At === "string" && typeof v.By === "object" && v.By !== null
}

/**
 * A change Knowledge Runtime made to an object: its type, and before against
 * after. Its object opens as the change left it, at the change's version.
 */
export function ChangeView({ change, open }: { change: Change; open?: boolean }) {
  return (
    <details open={open} className="overflow-hidden rounded-md border">
      <summary className="flex cursor-pointer flex-wrap items-center gap-2 bg-muted/50 px-3 py-2 text-sm">
        <Badge variant={change.Type === "invalidated" ? "destructive" : change.Type === "created" ? "default" : "secondary"}>
          {changeLabels[change.Type] ?? change.Type}
        </Badge>
        <KindBadge kind={change.Kind} />
        <ObjectLink kind={change.Kind} id={change.Object} version={change.Version} />
        <span className="text-muted-foreground">v{change.Version}</span>
      </summary>
      <DiffLines before={pretty(change.Before)} after={pretty(change.After)} />
    </details>
  )
}

const pretty = (value: unknown) => (value === null || value === undefined ? undefined : JSON.stringify(value, null, 2) + "\n")

export function Empty({ children }: { children: ReactNode }) {
  return <p className="text-sm text-muted-foreground">{children}</p>
}
