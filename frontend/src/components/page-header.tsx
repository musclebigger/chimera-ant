import type { ReactNode } from "react"

import { cn } from "@/lib/utils"

export function PageHeader({
  title,
  description,
  actions,
  compact = false,
}: {
  title: ReactNode
  description?: ReactNode
  actions?: ReactNode
  /** Over a workspace: one line, leaving it the height; the description a line, in full on hovering it. */
  compact?: boolean
}) {
  return (
    <div className={cn("flex flex-wrap justify-between", compact ? "mb-2 items-center gap-x-4 gap-y-1" : "mb-6 items-start gap-4")}>
      <div className="min-w-0 flex-1">
        <h1 className={cn("flex items-center gap-3 font-semibold tracking-tight", compact ? "text-xl" : "text-2xl")}>{title}</h1>
        {description &&
          (compact ? (
            <p className="truncate text-xs text-muted-foreground" title={typeof description === "string" ? description : undefined}>
              {description}
            </p>
          ) : (
            <p className="mt-1 text-sm text-muted-foreground">{description}</p>
          ))}
      </div>
      {actions && <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div>}
    </div>
  )
}
