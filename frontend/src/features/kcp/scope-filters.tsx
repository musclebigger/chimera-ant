import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { type Kind, type Scope, useKcpObjects } from "@/features/kcp/api"

const scopeLabels: Record<Scope, string> = { domain: "语义域", index: "索引", concept: "概念" }
const any = "__any__"

/** Narrows by a domain, an index or a concept, chosen among those in effect at the version read. */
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
