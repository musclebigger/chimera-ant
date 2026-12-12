import { Check } from "lucide-react"

import type { CollaborationType } from "@/api/types"
import { collaborationTypes, typeOrder } from "@/features/assemblies/collaboration"
import { cn } from "@/lib/utils"

/** The types of collaboration side by side, each with how it works and its rules. */
export function TypePicker({
  value,
  onSelect,
}: {
  value: CollaborationType | ""
  onSelect: (type: CollaborationType) => void
}) {
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      {typeOrder.map((type) => {
        const info = collaborationTypes[type]
        const selected = type === value
        return (
          <button
            key={type}
            type="button"
            onClick={() => onSelect(type)}
            aria-pressed={selected}
            className={cn(
              "flex flex-col gap-2 rounded-lg border bg-background p-4 text-left transition-colors hover:border-primary/50",
              selected && "border-primary ring-1 ring-primary",
            )}
          >
            <span className="flex items-center justify-between font-medium">
              {info.label}
              {selected && <Check className="size-4 text-primary" />}
            </span>
            <span className="text-sm text-muted-foreground">{info.summary}</span>
            <ul className="list-disc space-y-0.5 pl-4 text-xs text-muted-foreground">
              {info.rules.map((rule) => (
                <li key={rule}>{rule}</li>
              ))}
            </ul>
          </button>
        )
      })}
    </div>
  )
}
