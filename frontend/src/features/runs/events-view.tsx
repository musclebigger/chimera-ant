import { useState } from "react"

import { a2aEventKind, type RunEvent } from "@/api/types"
import { Badge } from "@/components/ui/badge"
import { stateLabel } from "@/features/test-runs/run-states"
import {
  parseToolCall,
  parseToolResult,
  toolEventKind,
  toolResultEventKind,
  toolSummary,
} from "@/features/test-runs/tool-events"
import { cn } from "@/lib/utils"

const timeOfDay = new Intl.DateTimeFormat("zh-CN", {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
})

/** Shows every agent's events, or one agent's. */
const everyone = ""

function describe(event: RunEvent): string {
  if (event.kind.startsWith("state.")) return `状态：${stateLabel(event.kind.slice("state.".length))}`
  if (event.kind === "blocked") return "等待写权限"
  if (event.kind === "text") return "模型输出"
  if (event.kind === toolEventKind) return `调用工具 ${parseToolCall(event.data)?.name ?? ""}`
  if (event.kind === toolResultEventKind) {
    const result = parseToolResult(event.data)
    return `${result?.error ? "工具出错" : "工具结果"} ${result?.name ?? ""}`
  }
  if (event.kind === a2aEventKind) return "协作消息"
  return event.kind
}

/**
 * What happened during a test run, in order, for every agent or for the one
 * picked: each round's state, what its model wrote, and the tools it called.
 */
export function EventsView({ events }: { events: RunEvent[] }) {
  const [agent, setAgent] = useState(everyone)
  if (events.length === 0) {
    return <p className="text-sm text-muted-foreground">还没有事件。</p>
  }
  const agents = [...new Set(events.flatMap((e) => (e.agent ? [e.agent] : [])))]
  const shown = agent === everyone ? events : events.filter((e) => e.agent === agent)

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap gap-1.5">
        {[everyone, ...agents].map((name) => (
          <button
            key={name}
            type="button"
            onClick={() => setAgent(name)}
            className={cn(
              "rounded-md border px-2 py-0.5 text-xs",
              name === agent ? "border-foreground bg-foreground text-background" : "hover:bg-muted",
              name !== everyone && "font-mono",
            )}
          >
            {name === everyone ? "全部" : name}
          </button>
        ))}
      </div>
      <ol className="space-y-1 text-sm">
        {shown.map((event, i) => (
          <li key={i} className="rounded-md px-2 py-1 odd:bg-muted/40">
            <div className="flex items-baseline gap-3">
              <span className="shrink-0 font-mono text-xs text-muted-foreground">
                {timeOfDay.format(new Date(event.time))}
              </span>
              <Badge variant={event.agent ? "secondary" : "outline"} className="shrink-0 font-mono">
                {event.agent ?? "协作"}
              </Badge>
              <span>{describe(event)}</span>
            </div>
            <EventBody event={event} />
          </li>
        ))}
      </ol>
    </div>
  )
}

function EventBody({ event }: { event: RunEvent }) {
  if (event.kind === "text" && event.data) {
    return <p className="mt-1 whitespace-pre-wrap">{event.data}</p>
  }
  if (event.kind === toolEventKind) {
    const call = parseToolCall(event.data)
    const summary = call && toolSummary(call)
    return summary ? (
      <pre className="mt-1 max-h-60 overflow-auto rounded bg-muted p-2 font-mono text-xs whitespace-pre-wrap">
        {summary}
      </pre>
    ) : null
  }
  if (event.kind === toolResultEventKind) {
    const result = parseToolResult(event.data)
    if (!result) return null
    return (
      <Details label={`输出（${result.output.length} 个字符${result.truncated ? `，另有 ${result.truncated} 字节未显示` : ""}）`}>
        <span className={cn(result.error && "text-destructive")}>{result.output || "（空）"}</span>
      </Details>
    )
  }
  return event.data ? <Details label={`详情（${event.data.length} 个字符）`}>{event.data}</Details> : null
}

function Details({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <details className="mt-1">
      <summary className="cursor-pointer text-xs text-muted-foreground">{label}</summary>
      <pre className="mt-1 max-h-80 overflow-auto rounded bg-muted p-2 text-xs whitespace-pre-wrap">{children}</pre>
    </details>
  )
}
