import { useMemo } from "react"
import { Link, useParams } from "react-router"

import { a2aEventKind } from "@/api/types"
import { PageHeader } from "@/components/page-header"
import { Badge } from "@/components/ui/badge"
import { evaluationSource } from "@/features/kcp/source"
import { conversation } from "@/features/runs/conversation"
import { stateLabel } from "@/features/runs/run-states"
import { parseToolCall, parseToolResult, toolEventKind, toolResultEventKind, toolSummary } from "@/features/runs/tool-events"
import { factLabel, groupEvents, spaceLabel, type Collaboration, type Fact, type Groups, type Space } from "./groups"
import { evaluationLabel, lastTaken, recordLabel, type TraceEvent } from "./record"
import { useEvaluationEvents } from "./use-evaluation-events"

const clock = new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit", second: "2-digit" })

function timeOf(event: TraceEvent) {
  const time = new Date(event.time)
  return Number.isNaN(time.getTime()) ? event.time : clock.format(time)
}
function EventLine({ event, children, label }: { event: TraceEvent; children?: React.ReactNode; label: string }) {
  return (
    <li data-seq={event.seq} data-event-kind={event.kind} data-event-space={event.space ?? ""}
      data-event-collaboration={event.collaboration ?? ""} data-event-round={event.round ?? ""}
      data-event-agent={event.agent ?? ""} data-event-evaluation={event.evaluation ?? ""} className="min-w-0 border-b border-border/60 py-2 last:border-0">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-xs">
        <span className="font-mono tabular-nums text-muted-foreground">#{event.seq}</span>
        <time className="tabular-nums text-muted-foreground">{timeOf(event)}</time>
        <span className="font-medium">{label}</span>
      </div>
      {children}
    </li>
  )
}
function Text({ value }: { value?: string }) {
  if (!value) return null
  if (value.length <= 240) return <pre className="mt-1 whitespace-pre-wrap break-words font-sans text-sm">{value}</pre>
  return (
    <details className="mt-1 text-sm">
      <summary className="cursor-pointer break-words text-muted-foreground">
        {value.slice(0, 160)}…（展开全部 {value.length} 字符）
      </summary>
      <pre className="mt-2 max-h-96 overflow-auto whitespace-pre-wrap break-words rounded-md bg-muted p-3 text-xs">{value}</pre>
    </details>
  )
}
function eventContent(event: TraceEvent): { label: string; content?: string } {
  if (event.kind.startsWith("state.")) return { label: "状态：" + stateLabel(event.kind.slice(6)), content: event.data }
  if (event.kind === "blocked") return { label: "等待写权限", content: event.data }
  if (event.kind === "text") return { label: "模型输出", content: event.data }
  if (event.kind === "answer.started") return { label: "回答开始" }
  if (event.kind === "answer.ended") return { label: "回答结束（非判分结果）", content: event.data }
  if (event.kind === toolEventKind) {
    const call = parseToolCall(event.data)
    if (call && typeof call.name === "string") {
      // Keep all arguments available; the common command/path summary helps scanning.
      const summary = toolSummary(call)
      return { label: "调用工具 " + call.name, content: [summary, JSON.stringify(call.input, null, 2)].filter(Boolean).join("\n") }
    }
    return { label: "调用工具", content: event.data }
  }
  if (event.kind === toolResultEventKind) {
    const result = parseToolResult(event.data)
    if (result && typeof result.name === "string" && typeof result.output === "string") {
      return {
        label: (result.error ? "工具出错 " : "工具结果 ") + result.name,
        content: (result.output || "（空）") + (result.truncated ? "\n另有 " + result.truncated + " 字节未记录" : ""),
      }
    }
    return { label: "工具结果", content: event.data }
  }
  if (event.kind === a2aEventKind) {
    try {
      // The runs parser accepts a RunEvent. Only the real collaboration ID
      // is mapped to its task field; no identity is derived from its spelling.
      const task = event.collaboration ?? ""
      const [message] = conversation(task, [{ ...event, task }])
      if (message) {
        return {
          label: "A2A 协作消息",
          content: [message.from || "入口", " → ", message.to || "入口", message.topic ? " [" + message.topic + "]" : "", " (" + message.state + ")\n", message.text].join(""),
        }
      }
    } catch { /* Retain the raw event when its schema cannot be parsed. */ }
    return { label: "A2A 协作消息", content: event.data }
  }
  return { label: event.kind, content: event.data }
}

function EventList({ events }: { events: TraceEvent[] }) {
  return (
    <ol className="min-w-0">
      {events.map((event) => {
        const { label, content } = eventContent(event)
        return <EventLine key={event.seq} event={event} label={label}><Text value={content} /></EventLine>
      })}
    </ol>
  )
}
function collaborationAnchor(collaboration: Collaboration) {
  return "collaboration-" + collaboration.first
}
function factTarget(groups: Groups, fact: Fact) {
  if (!fact.collaboration) return undefined
  const space = fact.event.kind === "taskagents.reported" ? "workers" : "task-agents"
  return groups.spaces.find((s) => s.id === space)?.collaborations.find((c) => c.id === fact.collaboration)
}
function FactList({ facts, groups }: { facts: Fact[]; groups: Groups }) {
  return (
    <ol>
      {facts.map((fact) => {
        const target = factTarget(groups, fact)
        return (
          <EventLine key={fact.event.seq} event={fact.event} label={factLabel(fact.event.kind)}>
            <div className="mt-1 flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted-foreground">
              <span>第 {fact.round} 轮</span>
              {fact.worker && <span>Worker {fact.worker}</span>}
              {fact.collaboration && (target ? (
                <a className="break-all text-foreground underline underline-offset-2" href={"#" + collaborationAnchor(target)}
                   onClick={() => { const node = document.getElementById(collaborationAnchor(target)); if (node instanceof HTMLDetailsElement) node.open = true }}>
                  协作 {fact.collaboration}
                </a>
              ) : <span className="break-all">来源协作 {fact.collaboration}（记录中暂不可定位）</span>)}
            </div>
            <Text value={fact.detail} />
          </EventLine>
        )
      })}
    </ol>
  )
}

function CollaborationView({ collaboration }: { collaboration: Collaboration }) {
  const count = collaboration.events.length + collaboration.rounds.reduce((n, round) => n + round.events.length, 0)
  return (
    <details id={collaborationAnchor(collaboration)} className="scroll-mt-4 border-b last:border-0">
      <summary className="cursor-pointer py-3 text-sm">
        <span className="break-all font-medium">{collaboration.id || "协作身份未记录"}</span>
        <span className="ml-2 text-xs text-muted-foreground">{count} 条事件 / {collaboration.rounds.length} 轮</span>
        {collaboration.state && <Badge className="ml-2" variant="outline">{stateLabel(collaboration.state)}</Badge>}
      </summary>
      <div className="space-y-3 pb-3 pl-4">
        {collaboration.events.length > 0 && (
          <div>
            <h4 className="mb-1 text-xs font-medium text-muted-foreground">协作事件</h4>
            <EventList events={collaboration.events} />
          </div>
        )}
        {collaboration.rounds.map((round) => (
          <section key={JSON.stringify([round.id, round.agent])} className="min-w-0 border-l-2 pl-3">
            <h4 className="flex flex-wrap items-center gap-2 text-xs font-medium">
              <span className="break-all">{round.agent || "Agent 身份未记录"}</span>
              <span className="break-all text-muted-foreground">{round.id || "轮次未记录"}</span>
              {round.state && <Badge variant="outline">{stateLabel(round.state)}</Badge>}
            </h4>
            <EventList events={round.events} />
          </section>
        ))}
      </div>
    </details>
  )
}

function SpaceView({ space, groups }: { space: Space; groups: Groups }) {
  return (
    <section data-space={space.id || "unknown"} className="min-w-0 rounded-lg border bg-card p-4">
      <h2 className="mb-2 flex items-center justify-between gap-2 text-base font-semibold">
        <span>{spaceLabel(space.id)}</span>
        <span className="text-xs font-normal text-muted-foreground">{space.collaborations.length} 个协作</span>
      </h2>
      {space.id === "" && <p className="mb-2 text-xs text-muted-foreground">旧记录没有空间信息，保留原有事件，不猜归属。</p>}
      {space.stages.length > 0 && (
        <div className="mb-4 rounded-md bg-muted/35 px-3 py-2">
          <h3 className="text-sm font-medium">阶段事实</h3>
          <FactList facts={space.stages} groups={groups} />
        </div>
      )}
      {space.tasks.map((task) => (
        <div key={task.id} className="mb-3 rounded-md border px-3 py-2">
          <h3 className="flex flex-wrap items-baseline gap-2 text-sm font-medium">
            <span className="break-all">任务 {task.id}</span>
            <Badge variant="secondary">{factLabel(task.facts[task.facts.length - 1].event.kind)}</Badge>
          </h3>
          <FactList facts={task.facts} groups={groups} />
        </div>
      ))}
      {space.collaborations.length === 0 && <p className="text-sm text-muted-foreground">尚无协作记录。</p>}
      {space.collaborations.map((c) => <CollaborationView key={c.first} collaboration={c} />)}
    </section>
  )
}

const connectionLabels = {
  connecting: "连接中", connected: "已连接", reconnecting: "重连中", ended: "记录流已结束", error: "记录流不可用",
}

export function EvaluationPage() {
  const { id = "" } = useParams()
  const watched = useEvaluationEvents(id)
  const groups = useMemo(() => groupEvents(watched.taken.events), [watched.taken.events])
  const overview = watched.overview
  const record = overview?.record.state === "live" && watched.end ? watched.end : overview?.record ?? watched.end
  const state = overview?.state
  const count = lastTaken(watched.taken)
  const spaces = ["task-agents", "workers", "semantic"].map((id) => groups.spaces.find((space) => space.id === id) ?? {
    id, collaborations: [], stages: [], tasks: [],
  }).concat(groups.spaces.filter((space) => !["task-agents", "workers", "semantic"].includes(space.id)))

  return (
    <>
      <PageHeader title="Agent 行为追踪" description="按 Evaluation 查看三个空间的真实运行记录。回答结束不代表判分结束。"
        actions={<>
          <Link className="text-sm underline underline-offset-4" to={evaluationSource(id).page}>查看语义产出</Link>
          <Link className="text-sm underline underline-offset-4" to="/taskboard">返回 Task Board</Link>
        </>} />
      <div className="mb-4 space-y-3 rounded-lg border bg-card p-4">
        <div>
          <h2 className="break-all text-lg font-semibold">{overview?.task ?? id}</h2>
          <p className="break-all text-xs text-muted-foreground">Evaluation {id}{overview && " / 提交 " + overview.submission}</p>
        </div>
        <dl className="grid grid-cols-1 gap-3 border-t pt-3 sm:grid-cols-4">
          <div><dt className="text-xs text-muted-foreground">Evaluation</dt><dd data-evaluation-state={state ?? "unknown"} className="mt-1">
            <Badge variant={state === "failed" ? "destructive" : "outline"}>{state ? evaluationLabel(state) : "未知"}</Badge>
          </dd></div>
          <div><dt className="text-xs text-muted-foreground">记录</dt><dd data-record-state={record?.state ?? "unknown"} className="mt-1">
            <Badge variant={record?.state === "incomplete" || record?.state === "unreadable" ? "destructive" : "outline"}>
              {record && state ? recordLabel(record.state, state) : "未知"}
            </Badge>
          </dd></div>
          <div><dt className="text-xs text-muted-foreground">连接</dt><dd data-connection-state={watched.connection} className="mt-1">
            <Badge variant={watched.connection === "error" ? "destructive" : "secondary"}>{connectionLabels[watched.connection]}</Badge>
          </dd></div>
          <div><dt className="text-xs text-muted-foreground">收到的连续事件</dt><dd data-event-count={count} className="mt-1 font-mono text-sm">{count} 条{record && <span className="ml-2 font-sans text-xs text-muted-foreground">记录快照 {record.events} 条</span>}</dd></div>
        </dl>
        {overview?.reason && <p className="break-words text-sm text-destructive">{overview.reason}</p>}
        {record?.problem && <p className="break-words text-sm text-destructive">{record.problem}</p>}
        {watched.end?.state === "incomplete" && watched.end.problem && watched.end.problem !== record?.problem && <p className="break-words text-sm text-destructive">{watched.end.problem}</p>}
        {watched.overviewError && <p role="alert" className="break-words text-sm text-destructive">概况无法确认：{watched.overviewError}{overview && "（保留最后一次读取）"}</p>}
        {watched.streamError && <p role="status" className="break-words text-sm text-muted-foreground">{watched.streamError}</p>}
      </div>
      {groups.answer.length > 0 && <section className="mb-4 rounded-lg border px-4 py-2"><h2 className="text-sm font-medium">回答过程</h2><EventList events={groups.answer} /></section>}
      <div className="grid items-start gap-4 xl:grid-cols-3">
        {spaces.map((space) => <SpaceView key={space.id} space={space} groups={groups} />)}
      </div>
    </>
  )
}
