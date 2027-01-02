import { diffRows } from "@/features/runs/diff"
import { cn } from "@/lib/utils"

/** A line diff from before to after, unchanged runs folded. */
export function DiffLines({ before, after }: { before?: string; after?: string }) {
  const rows = diffRows(before, after)
  return (
    <pre className="overflow-x-auto py-1 font-mono text-xs leading-5">
      {rows.map((row, i) =>
        row.kind === "folded" ? (
          <div key={i} className="bg-muted/40 px-3 text-muted-foreground">
            … {row.count} 行未改动
          </div>
        ) : (
          <div
            key={i}
            className={cn(
              "px-3 whitespace-pre",
              row.kind === "added" && "bg-emerald-50 text-emerald-900",
              row.kind === "removed" && "bg-red-50 text-red-900",
            )}
          >
            {row.kind === "added" ? "+ " : row.kind === "removed" ? "- " : "  "}
            {row.text}
          </div>
        ),
      )}
    </pre>
  )
}
