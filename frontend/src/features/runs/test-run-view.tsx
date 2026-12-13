import { Square, Trash2 } from "lucide-react"
import { toast } from "sonner"

import { api } from "@/api/client"
import { useCancelTestRun, useDeleteTestRun, useTestRun } from "@/api/queries"
import { ConfirmButton } from "@/components/confirm-button"
import { LoadError, Loading } from "@/components/query-state"
import { Button } from "@/components/ui/button"
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { ChangesView } from "@/features/runs/changes-view"
import { RunBody } from "@/features/runs/run-body"
import { StateBadge } from "@/features/runs/state-badge"
import { useRunEvents } from "@/features/runs/use-run-events"
import { formatDuration, formatTime } from "@/lib/format"

/**
 * One test run: the answer, the messages the agents exchanged, the files they
 * changed, what they put in the warehouses, and what happened. An ended run
 * can be deleted, with everything it left.
 */
export function TestRunView({ runID, onDeleted }: { runID: string; onDeleted: () => void }) {
  const run = useTestRun(runID)
  const { events } = useRunEvents(api.testRunEventsURL(runID))
  const cancel = useCancelTestRun()
  const remove = useDeleteTestRun(run.data?.assembly ?? "")

  if (run.isPending) return <Loading />
  if (run.isError) return <LoadError error={run.error} />
  const r = run.data
  const ended = !!r.ended_at

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          测试运行 <span className="font-mono">{r.harness}</span>
          <StateBadge state={r.state} />
        </CardTitle>
        <CardDescription>
          开始于 {formatTime(r.started_at)}
          {r.ended_at && `，用时 ${formatDuration(r.started_at, r.ended_at)}`}
          <span className="block font-mono text-xs">{r.workspace}</span>
        </CardDescription>
        {ended ? (
          <CardAction>
            <ConfirmButton
              variant="outline"
              size="sm"
              disabled={remove.isPending}
              title="删除这次测试运行？"
              description="它的记录、事件和现场（workspace 副本、数仓、会话）都会被删除，不能恢复。"
              confirm="删除"
              destructive
              onConfirm={() =>
                remove.mutate(r.id, {
                  onSuccess: onDeleted,
                  onError: (error) => toast.error("删除失败", { description: error.message }),
                })
              }
            >
              <Trash2 />
              删除
            </ConfirmButton>
          </CardAction>
        ) : (
          <CardAction>
            <Button
              variant="outline"
              size="sm"
              disabled={cancel.isPending}
              onClick={() =>
                cancel.mutate(r.id, {
                  onError: (error) => toast.error("取消失败", { description: error.message }),
                })
              }
            >
              <Square />
              取消
            </Button>
          </CardAction>
        )}
      </CardHeader>
      <CardContent>
        <RunBody
          runID={r.id}
          input={r.input}
          output={r.output}
          error={r.error}
          ended={ended}
          events={events}
          tabs={[
            {
              value: "changes",
              label: <>文件改动{ended && `（${r.changes.length}）`}</>,
              content: ended ? (
                <ChangesView changes={r.changes} />
              ) : (
                <p className="text-sm text-muted-foreground">运行结束后显示改动了哪些文件。</p>
              ),
            },
            {
              value: "warehouses",
              label: <>数仓{ended && `（${r.warehouse_changes.length}）`}</>,
              content: ended ? (
                <ChangesView changes={r.warehouse_changes} empty="没有往数仓里放任何东西。" />
              ) : (
                <p className="text-sm text-muted-foreground">测试运行时数仓都是空的，运行结束后显示 agent 往里面放了什么。</p>
              ),
            },
          ]}
        />
      </CardContent>
    </Card>
  )
}
