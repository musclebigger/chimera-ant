import { Square, Trash2 } from "lucide-react"
import { toast } from "sonner"

import { useCancelTestRun, useDeleteTestRun, useTestRun } from "@/api/queries"
import { ConfirmButton } from "@/components/confirm-button"
import { LoadError, Loading } from "@/components/query-state"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { ChangesView } from "@/features/test-runs/changes-view"
import { answerState, conversation } from "@/features/test-runs/conversation"
import { ConversationView } from "@/features/test-runs/conversation-view"
import { EventsView } from "@/features/test-runs/events-view"
import { StateBadge } from "@/features/test-runs/state-badge"
import { useRunEvents } from "@/features/test-runs/use-run-events"
import { formatDuration, formatTime } from "@/lib/format"

/**
 * One test run: the answer, the messages the agents exchanged, the files they
 * changed, what they put in the warehouses, and what happened. An ended run
 * can be deleted, with everything it left.
 */
export function TestRunView({ runID, onDeleted }: { runID: string; onDeleted: () => void }) {
  const run = useTestRun(runID)
  const { events } = useRunEvents(runID)
  const cancel = useCancelTestRun()
  const remove = useDeleteTestRun(run.data?.assembly ?? "")

  if (run.isPending) return <Loading />
  if (run.isError) return <LoadError error={run.error} />
  const r = run.data
  const ended = !!r.ended_at
  const messages = conversation(r.id, events)
  // While running, show what the agents have written so far.
  const liveText = events
    .filter((e) => e.kind === "text" && e.data)
    .map((e) => e.data)
    .join("\n\n")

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
      <CardContent className="space-y-5">
        <Section title="任务">
          <Text>{r.input || "（空）"}</Text>
        </Section>
        <Section
          title={
            <>
              回复
              {ended && answerState(messages) === "input-required" && <Badge variant="secondary">在等你回答</Badge>}
            </>
          }
        >
          {ended ? (
            <Text>{r.output || "（空）"}</Text>
          ) : liveText ? (
            <Text>{liveText}</Text>
          ) : (
            <p className="text-sm text-muted-foreground">运行中…</p>
          )}
        </Section>
        {r.error && (
          <Section title="错误">
            <Text className="bg-destructive/5 text-destructive">{r.error}</Text>
          </Section>
        )}
        <Tabs defaultValue="conversation">
          <TabsList>
            <TabsTrigger value="conversation">对话（{messages.length}）</TabsTrigger>
            <TabsTrigger value="changes">文件改动{ended && `（${r.changes.length}）`}</TabsTrigger>
            <TabsTrigger value="warehouses">数仓{ended && `（${r.warehouse_changes.length}）`}</TabsTrigger>
            <TabsTrigger value="events">运行过程（{events.length}）</TabsTrigger>
          </TabsList>
          <TabsContent value="conversation" className="mt-3">
            <ConversationView messages={messages} />
          </TabsContent>
          <TabsContent value="changes" className="mt-3">
            {ended ? (
              <ChangesView changes={r.changes} />
            ) : (
              <p className="text-sm text-muted-foreground">运行结束后显示改动了哪些文件。</p>
            )}
          </TabsContent>
          <TabsContent value="warehouses" className="mt-3">
            {ended ? (
              <ChangesView changes={r.warehouse_changes} empty="没有往数仓里放任何东西。" />
            ) : (
              <p className="text-sm text-muted-foreground">测试运行时数仓都是空的，运行结束后显示 agent 往里面放了什么。</p>
            )}
          </TabsContent>
          <TabsContent value="events" className="mt-3">
            <EventsView events={events} />
          </TabsContent>
        </Tabs>
      </CardContent>
    </Card>
  )
}

function Section({ title, children }: { title: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="space-y-1.5">
      <div className="flex items-center gap-2 text-sm font-medium">{title}</div>
      {children}
    </div>
  )
}

function Text({ className, children }: { className?: string; children: React.ReactNode }) {
  return (
    <pre className={`max-h-96 overflow-auto rounded-md bg-muted p-3 text-sm whitespace-pre-wrap ${className ?? ""}`}>
      {children}
    </pre>
  )
}
