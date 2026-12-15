import { RefreshCw } from "lucide-react"
import { useState } from "react"

import { useFile, useFiles } from "@/api/queries"
import type { DeploymentTree } from "@/api/types"
import { LoadError, Loading } from "@/components/query-state"
import { Button } from "@/components/ui/button"
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { formatTime } from "@/lib/format"
import { cn } from "@/lib/utils"

const trees: { tree: DeploymentTree; label: string }[] = [
  { tree: "warehouses", label: "数仓" },
  { tree: "workspace", label: "Workspace" },
]

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

/** What is in a deployment's warehouses and workspace, a text file shown when picked. */
export function FilesView({ deployment }: { deployment: string }) {
  const [tree, setTree] = useState<DeploymentTree>("warehouses")
  const [picked, setPicked] = useState<string>()
  const files = useFiles(deployment, tree)
  const file = useFile(deployment, tree, picked)

  return (
    <div className="grid items-start gap-4 lg:grid-cols-[24rem_minmax(0,1fr)]">
      <Card>
        <CardHeader>
          <CardTitle className="flex gap-1.5">
            {trees.map(({ tree: t, label }) => (
              <button
                key={t}
                type="button"
                onClick={() => {
                  setTree(t)
                  setPicked(undefined)
                }}
                className={cn(
                  "rounded-md border px-2 py-0.5 text-sm font-normal",
                  t === tree ? "border-foreground bg-foreground text-background" : "hover:bg-muted",
                )}
              >
                {label}
              </button>
            ))}
          </CardTitle>
          <CardDescription>跨任务保留的文件。</CardDescription>
          <CardAction>
            <Button
              variant="ghost"
              size="sm"
              onClick={() => Promise.all([files.refetch(), picked && file.refetch()])}
              disabled={files.isFetching}
            >
              <RefreshCw />
              刷新
            </Button>
          </CardAction>
        </CardHeader>
        <CardContent>
          {files.isPending ? (
            <Loading />
          ) : files.isError ? (
            <LoadError error={files.error} />
          ) : files.data.length === 0 ? (
            <p className="text-sm text-muted-foreground">还没有文件。</p>
          ) : (
            <ul className="space-y-0.5">
              {files.data.map((f) => (
                <li key={f.path}>
                  <button
                    type="button"
                    onClick={() => setPicked(f.path)}
                    className={cn(
                      "flex w-full items-baseline gap-2 rounded-md px-2 py-1 text-left text-sm hover:bg-muted",
                      f.path === picked && "bg-muted",
                    )}
                  >
                    <span className="truncate font-mono">{f.path}</span>
                    <span className="ml-auto shrink-0 text-xs text-muted-foreground">{formatSize(f.size)}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>
      {picked ? (
        <Card>
          <CardHeader>
            <CardTitle className="font-mono text-sm break-all">{picked}</CardTitle>
            {file.data && (
              <CardDescription>
                {formatSize(file.data.size)}，修改于 {formatTime(file.data.modified)}
              </CardDescription>
            )}
          </CardHeader>
          <CardContent>
            {file.isPending ? (
              <Loading />
            ) : file.isError ? (
              <LoadError error={file.error} />
            ) : file.data.text === undefined ? (
              <p className="text-sm text-muted-foreground">不是文本文件，或超过 1 MB，这里不显示内容。</p>
            ) : (
              <pre className="max-h-[70vh] overflow-auto rounded-md bg-muted p-3 text-xs whitespace-pre-wrap">
                {file.data.text}
              </pre>
            )}
          </CardContent>
        </Card>
      ) : (
        <div className="rounded-lg border border-dashed bg-background py-16 text-center text-sm text-muted-foreground">
          在左边选一个文件查看。
        </div>
      )}
    </div>
  )
}
