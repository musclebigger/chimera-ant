import { Plus, X } from "lucide-react"

import type { Access, Grant } from "@/api/types"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"

/** Edits the paths of a tree — the workspace, or the warehouses — an instance may access. */
export function GrantsEditor({
  value,
  onChange,
  empty,
  placeholder,
  newPath,
  addLabel,
}: {
  value: Grant[]
  onChange: (value: Grant[]) => void
  /** Shown when nothing is granted. */
  empty: string
  placeholder: string
  /** The path a newly added grant starts with. */
  newPath: string
  addLabel: string
}) {
  const update = (i: number, grant: Grant) => onChange(value.map((g, j) => (j === i ? grant : g)))

  return (
    <div className="space-y-2">
      {value.length === 0 && <p className="text-sm text-muted-foreground">{empty}</p>}
      {value.map((grant, i) => (
        <div key={i} className="flex items-center gap-2">
          <Input
            className="flex-1 font-mono"
            placeholder={placeholder}
            value={grant.path}
            onChange={(e) => update(i, { ...grant, path: e.target.value })}
          />
          <Select value={grant.access} onValueChange={(access) => update(i, { ...grant, access: access as Access })}>
            <SelectTrigger className="w-28">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="read">只读</SelectItem>
              <SelectItem value="write">可写</SelectItem>
            </SelectContent>
          </Select>
          <Button
            type="button"
            variant="ghost"
            size="icon"
            onClick={() => onChange(value.filter((_, j) => j !== i))}
            aria-label="移除"
          >
            <X />
          </Button>
        </div>
      ))}
      <Button type="button" variant="outline" size="sm" onClick={() => onChange([...value, { path: newPath, access: "read" }])}>
        <Plus />
        {addLabel}
      </Button>
    </div>
  )
}
