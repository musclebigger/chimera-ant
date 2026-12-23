import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { type Kind, type Scope, useKcpObjects, useKcpOverview } from "@/features/kcp/api"

const scopeLabels: Record<Scope, string> = { domain: "语义域", index: "索引", concept: "概念" }
const any = "__any__"

/** Narrows by a domain, chosen among the domains in effect now. */
export function DomainFilter({ value, disabled, onChange }: { value?: string; disabled: boolean; onChange: (v?: string) => void }) {
  const overview = useKcpOverview()
  return (
    <Select value={value ?? any} disabled={disabled} onValueChange={(v) => onChange(v === any ? undefined : v)}>
      <SelectTrigger className="w-44">
        <SelectValue placeholder="语义域" />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={any}>所有语义域</SelectItem>
        {(overview.data?.Domains ?? []).map((d) => (
          <SelectItem key={d.ID} value={d.ID}>
            {d.Name}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

/** Narrows by an index or a concept, chosen among those at the version read. */
export function ObjectFilter({
  kind,
  scope,
  version,
  value,
  disabled,
  onChange,
}: {
  kind: Kind
  scope: Scope
  version?: number
  value?: string
  disabled: boolean
  onChange: (v?: string) => void
}) {
  const options = useKcpObjects({ kind, version }, !disabled)
  const items = (options.data?.Items ?? []).filter((it) => it.State === "active" || it.ID === value)
  return (
    <Select value={value ?? any} disabled={disabled} onValueChange={(v) => onChange(v === any ? undefined : v)}>
      <SelectTrigger className="w-52">
        <SelectValue placeholder={scopeLabels[scope]} />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={any}>所有{scopeLabels[scope]}</SelectItem>
        {items.map((it) => (
          <SelectItem key={it.ID} value={it.ID}>
            {it.Label || it.ID}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
