import { Square } from "lucide-react"
import { toast } from "sonner"

import { api } from "@/api/client"
import { useCancelTask, useTask } from "@/api/queries"
import { LoadError, Loading } from "@/components/query-state"
import { Button } from "@/components/ui/button"
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { RunBody } from "@/features/runs/run-body"
import { StateBadge } from "@/features/runs/state-badge"
import { useRunEvents } from "@/features/runs/use-run-events"
import { formatDuration, formatTime } from "@/lib/format"

/** One task of a deployment: queued, running or ended, with what happened in it. */
export function TaskView({ deployment, taskID }: { deployment: string; taskID: string }) {
  const task = useTask(deployment, taskID)
  const { events } = useRunEvents(api.taskEventsURL(deployment, taskID))
  const cancel = useCancelTask(deployment)

  if (task.isPending) return <Loading />
  if (task.isError) return <LoadError error={task.error} />
  const t = task.data
  const ended = !!t.ended_at

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          任务 <span className="font-mono">{t.harness}</span>
          <StateBadge state={t.state} />
        </CardTitle>
        <CardDescription>
          派于 {formatTime(t.queued_at)}
          {t.started_at && `，开始于 ${formatTime(t.started_at)}`}
          {t.started_at && t.ended_at && `，用时 ${formatDuration(t.started_at, t.ended_at)}`}
        </CardDescription>
        {!ended && (
          <CardAction>
            <Button
              variant="outline"
              size="sm"
              disabled={cancel.isPending}
              onClick={() =>
                cancel.mutate(t.id, { onError: (error) => toast.error("取消失败", { description: error.message }) })
              }
            >
              <Square />
              {t.state === "queued" ? "撤销" : "取消"}
            </Button>
          </CardAction>
        )}
      </CardHeader>
      <CardContent>
        {t.state === "queued" ? (
          <p className="text-sm text-muted-foreground">排队中：前面的任务都结束后开始。</p>
        ) : (
          <RunBody runID={t.id} input={t.input} output={t.output} error={t.error} ended={ended} events={events} />
        )}
      </CardContent>
    </Card>
  )
}
