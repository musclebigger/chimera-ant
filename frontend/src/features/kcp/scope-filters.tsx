import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { type Kind, type Scope, useKcpObjects } from "@/features/kcp/api"
import { anyValue, asValue, fromValue } from "@/features/kcp/choice"

const scopeLabels: Record<Scope, string> = { domain: "语义域", index: "索引", concept: "概念" }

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
    <Select value={value === undefined ? anyValue : asValue(value)} disabled={disabled} onValueChange={(v) => onChange(fromValue(v))}>
      <SelectTrigger className="w-52">
        <SelectValue placeholder={scopeLabels[scope]} />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={anyValue}>所有{scopeLabels[scope]}</SelectItem>
        {items.map((it) => (
          <SelectItem key={it.ID} value={asValue(it.ID)}>
            {it.Label || it.ID}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
