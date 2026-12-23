import type { Change } from "@/api/types"
import { Badge } from "@/components/ui/badge"
import { diffRows } from "@/features/runs/diff"
import { cn } from "@/lib/utils"

const kinds: Record<Change["kind"], string> = { added: "新增", modified: "修改", deleted: "删除" }

/** The files a test run changed in its copy of the workspace, or put in the warehouses. */
export function ChangesView({ changes, empty = "没有改动任何文件。" }: { changes: Change[]; empty?: string }) {
  if (changes.length === 0) {
    return <p className="text-sm text-muted-foreground">{empty}</p>
  }
  return (
    <div className="space-y-3">
      {changes.map((change) => (
        <details key={change.path} open={changes.length <= 10} className="overflow-hidden rounded-md border">
          <summary className="flex cursor-pointer items-center gap-2 bg-muted/50 px-3 py-2 text-sm">
            <Badge variant={change.kind === "deleted" ? "destructive" : change.kind === "added" ? "default" : "secondary"}>
              {kinds[change.kind]}
            </Badge>
            <span className="font-mono">{change.path}</span>
          </summary>
          {change.text ? (
            <DiffLines before={change.before} after={change.after} />
          ) : (
            <p className="px-3 py-2 text-sm text-muted-foreground">二进制文件或超过 1 MiB 的文件，不显示内容。</p>
          )}
        </details>
      ))}
    </div>
  )
}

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
