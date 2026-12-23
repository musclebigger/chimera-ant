import { Link } from "react-router"

import { Loading, LoadError } from "@/components/query-state"
import { Badge } from "@/components/ui/badge"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useKcpRuns } from "@/features/kcp/api"
import { exitReasonLabels, runStateLabels } from "@/features/kcp/labels"
import { Empty } from "@/features/kcp/parts"
import { formatTime } from "@/lib/format"

/**
 * The Semantic Runs, latest first: how each went and why it ended, and the
 * way to what it changed. Observed only: the panel dispatches no work and
 * moves no run on.
 */
export function RunsPage() {
  const runs = useKcpRuns()
  if (runs.isPending) return <Loading />
  if (runs.isError) return <LoadError error={runs.error} />
  if (runs.data.length === 0) return <Empty>还没有 Semantic Run。</Empty>
  return (
    <div className="rounded-lg border bg-background">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Run</TableHead>
            <TableHead>状态</TableHead>
            <TableHead>层数</TableHead>
            <TableHead>结束原因</TableHead>
            <TableHead>开始时间</TableHead>
            <TableHead />
          </TableRow>
        </TableHeader>
        <TableBody>
          {runs.data.toReversed().map((r) => (
            <TableRow key={r.ID}>
              <TableCell className="font-mono text-xs">{r.ID}</TableCell>
              <TableCell>
                <Badge variant={r.State === "forced" ? "destructive" : r.State === "running" ? "default" : "secondary"}>
                  {runStateLabels[r.State] ?? r.State}
                </Badge>
              </TableCell>
              <TableCell>{(r.Layers ?? []).length}</TableCell>
              <TableCell className="whitespace-normal text-muted-foreground">
                {exitReasonLabels[r.Exit.Reason] ?? r.Exit.Reason}
                {r.Exit.Detail && `：${r.Exit.Detail}`}
              </TableCell>
              <TableCell className="text-muted-foreground">{formatTime(r.Started)}</TableCell>
              <TableCell>
                <Link to={`/kcp/diff?run=${encodeURIComponent(r.ID)}`} className="text-sm text-primary hover:underline">
                  它的变更
                </Link>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}
