import { a2aEventKind, type RunEvent } from "@/api/types"
import { stateLabel } from "@/features/test-runs/task-states"

const timeOfDay = new Intl.DateTimeFormat("zh-CN", {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
})

function describe(event: RunEvent): string {
  if (event.kind.startsWith("state.")) return `状态：${stateLabel(event.kind.slice("state.".length))}`
  if (event.kind === "retry") return "失败，重试"
  if (event.kind === "blocked") return "排队等待资源"
  if (event.kind === "text") return "模型输出"
  if (event.kind === a2aEventKind) return "协作消息"
  return event.kind
}

/** What happened during a test run, in order. Events of the agents' rounds are marked. */
export function EventsView({ runID, events }: { runID: string; events: RunEvent[] }) {
  if (events.length === 0) {
    return <p className="text-sm text-muted-foreground">还没有事件。</p>
  }
  return (
    <ol className="space-y-1 text-sm">
      {events.map((event, i) => (
        <li key={i} className="rounded-md px-2 py-1 odd:bg-muted/40">
          <div className="flex items-baseline gap-3">
            <span className="shrink-0 font-mono text-xs text-muted-foreground">
              {timeOfDay.format(new Date(event.time))}
            </span>
            {event.task !== runID && (
              <span className="shrink-0 font-mono text-xs text-muted-foreground">轮次 {event.task}</span>
            )}
            <span>{describe(event)}</span>
          </div>
          {event.kind === "text" && event.data ? (
            <p className="mt-1 whitespace-pre-wrap">{event.data}</p>
          ) : (
            event.data && (
              <details className="mt-1">
                <summary className="cursor-pointer text-xs text-muted-foreground">
                  详情（{event.data.length} 个字符）
                </summary>
                <pre className="mt-1 max-h-80 overflow-auto rounded bg-muted p-2 text-xs whitespace-pre-wrap">
                  {event.data}
                </pre>
              </details>
            )
          )}
        </li>
      ))}
    </ol>
  )
}
