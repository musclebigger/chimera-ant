import { ArrowDown, ArrowUp, X } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"

/** Picks prompt fragments in order; the system prompt joins them as listed. */
export function PromptPicker({
  value,
  available,
  onChange,
}: {
  value: string[]
  available: string[]
  onChange: (value: string[]) => void
}) {
  const move = (from: number, to: number) => {
    const next = [...value]
    next.splice(to, 0, ...next.splice(from, 1))
    onChange(next)
  }
  const addable = available.filter((name) => !value.includes(name))

  return (
    <div className="space-y-2">
      {value.length === 0 ? (
        <p className="text-sm text-muted-foreground">不追加 system prompt，只使用 agent 内置的。</p>
      ) : (
        <ol className="space-y-1">
          {value.map((name, i) => (
            <li key={name} className="flex items-center gap-2 rounded-md border bg-muted/40 py-1 pr-1 pl-3 text-sm">
              <span className="w-5 text-muted-foreground">{i + 1}.</span>
              <span className="flex-1 truncate font-mono">{name}</span>
              {!available.includes(name) && <span className="text-xs text-destructive">片段不存在</span>}
              <Button type="button" variant="ghost" size="icon" disabled={i === 0} onClick={() => move(i, i - 1)} aria-label="上移">
                <ArrowUp />
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                disabled={i === value.length - 1}
                onClick={() => move(i, i + 1)}
                aria-label="下移"
              >
                <ArrowDown />
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                onClick={() => onChange(value.filter((_, j) => j !== i))}
                aria-label="移除"
              >
                <X />
              </Button>
            </li>
          ))}
        </ol>
      )}
      {/* Remounting on every change resets the picker to its placeholder. */}
      <Select key={value.join("\n")} onValueChange={(name) => onChange([...value, name])} disabled={addable.length === 0}>
        <SelectTrigger className="w-full">
          <SelectValue placeholder={addable.length === 0 ? "没有可添加的片段" : "添加片段…"} />
        </SelectTrigger>
        <SelectContent>
          {addable.map((name) => (
            <SelectItem key={name} value={name} className="font-mono">
              {name}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}
