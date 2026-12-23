import { useQueryClient } from "@tanstack/react-query"
import { Bot, Loader2, Plus, Send, Square, WifiOff, Wrench } from "lucide-react"
import { useEffect, useRef, useState } from "react"
import Markdown from "react-markdown"
import remarkGfm from "remark-gfm"
import { toast } from "sonner"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { kcpApi, type Question, useConversations, useKcpAssistant, useKcpOverview } from "@/features/kcp/api"
import { CorrectionDialog } from "@/features/kcp/correction-dialog"
import { correctionTypeLabels, kindLabels } from "@/features/kcp/labels"
import { Empty, ObjectLink } from "@/features/kcp/parts"
import { usePerson } from "@/features/kcp/person"
import { doing, type Proposed, proposedOps, type Step, type Turn, transcript } from "@/features/kcp/transcript"
import { useRunEvents } from "@/features/runs/use-run-events"
import { formatTime } from "@/lib/format"

const remembered = (person: string) => `kcp.assistant.${person}`

/**
 * The panel's assistant: an agent serving the person at the panel, asked
 * about the graph as they would ask a colleague, with what they have in view.
 * It reads what they can read, and proposes corrections, which they review
 * and submit themselves: it submits nothing.
 */
export function AssistantPanel({ context }: { context: Question["context"] }) {
  const person = usePerson()
  const status = useKcpAssistant()
  const conversations = useConversations(person)
  const client = useQueryClient()
  const [chosen, setChosen] = useState<string | undefined>(() => (person ? (localStorage.getItem(remembered(person)) ?? undefined) : undefined))
  const current = conversations.data?.find((c) => c.id === chosen) ?? conversations.data?.[0]

  const choose = (id: string) => {
    setChosen(id)
    localStorage.setItem(remembered(person), id)
  }
  const start = async () => {
    try {
      const c = await kcpApi.startConversation(person)
      await client.invalidateQueries({ queryKey: ["kcp", "assistant", "conversations", person] })
      choose(c.id)
    } catch (error) {
      toast.error("没能开始新对话", { description: error instanceof Error ? error.message : String(error) })
    }
  }

  if (!person) return <Empty>先在右上角填上你的名字：助理以你的身份为你服务。</Empty>
  if (status.data && !status.data.available) {
    return (
      <div className="space-y-2 text-sm">
        <p className="font-medium">助理还不能用</p>
        <p className="text-muted-foreground break-words">{status.data.reason}</p>
        <p className="text-xs text-muted-foreground">
          用 <code>-assistant-credential</code>（credentials.json 里的一个凭证）和 <code>-assistant-model</code> 启动 host，助理就用这个凭证和模型运行（Claude Code 经 API 接入，不用订阅）。
        </p>
      </div>
    )
  }
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2">
      <div className="flex items-center gap-2">
        <Bot className="size-4 shrink-0 text-muted-foreground" />
        {conversations.data && conversations.data.length > 0 ? (
          <Select value={current?.id} onValueChange={choose}>
            <SelectTrigger className="h-8 min-w-0 flex-1 text-xs">
              <SelectValue placeholder="选一段对话" />
            </SelectTrigger>
            <SelectContent>
              {conversations.data.map((c) => (
                <SelectItem key={c.id} value={c.id}>
                  {formatTime(c.created)} · {c.questions} 问
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : (
          <span className="flex-1 text-xs text-muted-foreground">{status.data?.model ? `模型 ${status.data.model}` : ""}</span>
        )}
        <Button size="sm" variant="outline" className="h-8" onClick={start}>
          <Plus className="size-4" />
          新对话
        </Button>
      </div>
      {current ? (
        <Chat key={current.id} id={current.id} context={context} />
      ) : (
        <div className="flex flex-1 flex-col items-center justify-center gap-3 text-center text-sm text-muted-foreground">
          <p>问它图谱里的任何事，比如「N-03 为什么被反驳？证据可靠吗？」。它会查证据链、变更和纠正记录，发现错的地方会拟好纠正给你检查。</p>
          <Button size="sm" onClick={start}>
            开始对话
          </Button>
        </div>
      )}
    </div>
  )
}

/** A conversation: what was asked and answered, and a question to ask with what is in view. */
function Chat({ id, context }: { id: string; context: Question["context"] }) {
  const { events, connected } = useRunEvents(kcpApi.conversationEventsURL(id))
  const turns = transcript(events)
  const last = turns.at(-1)
  const answering = last?.state === "running"
  const client = useQueryClient()
  const [text, setText] = useState("")
  const [sending, setSending] = useState(false)
  const [reviewing, setReviewing] = useState<Proposed>()
  const overview = useKcpOverview()
  const end = useRef<HTMLDivElement>(null)
  const box = useRef<HTMLTextAreaElement>(null)
  useEffect(() => {
    end.current?.scrollIntoView({ block: "end" })
  }, [events.length])

  // Nothing to ask yet: what to ask goes in the box.
  const ask = async () => {
    const question = text.trim()
    if (!question) {
      box.current?.focus()
      return
    }
    if (sending || answering) return
    setSending(true)
    try {
      await kcpApi.ask(id, { text: question, context })
      setText("")
      void client.invalidateQueries({ queryKey: ["kcp", "assistant", "conversations"] })
    } catch (error) {
      toast.error("没能问出去", { description: error instanceof Error ? error.message : String(error) })
    } finally {
      setSending(false)
    }
  }

  return (
    <>
      <div className="min-h-0 flex-1 space-y-3 overflow-y-auto rounded-md border bg-muted/20 p-2 text-sm">
        {turns.length === 0 && <p className="p-2 text-muted-foreground">还没有问过。</p>}
        {turns.map((t) => (
          <div key={t.id} className="space-y-2">
            <div className="ml-8 rounded-lg bg-primary px-3 py-2 whitespace-pre-wrap text-primary-foreground">{t.question}</div>
            {t.steps.map((s, i) => (
              <StepView key={i} step={s} onReview={setReviewing} />
            ))}
            {t.state !== "running" && t.state !== "succeeded" && (
              <p className="text-xs text-destructive">
                {t.state === "cancelled" ? "停下了。" : `没答完（${t.state}）`}
                {t.error && `：${t.error}`}
              </p>
            )}
          </div>
        ))}
        <div ref={end} />
      </div>
      {/* Keyed by the events, so that it counts from the last thing that happened. */}
      {answering && last && <AnswerStatus key={events.length} turn={last} connected={connected} />}
      <div className="space-y-1.5">
        <Textarea
          ref={box}
          rows={3}
          value={text}
          placeholder="问助理……（Enter 发送，Shift+Enter 换行）"
          onChange={(event) => setText(event.target.value)}
          onKeyDown={(event) => {
            // Enter while an input method composes picks what it composes.
            if (event.key !== "Enter" || event.shiftKey || event.nativeEvent.isComposing) return
            event.preventDefault()
            void ask()
          }}
        />
        <div className="flex items-center justify-between gap-2">
          <span className="min-w-0 truncate text-xs text-muted-foreground">带上：{describe(context)}</span>
          {answering ? (
            <Button size="sm" variant="outline" onClick={() => kcpApi.stopAnswer(id).catch(() => undefined)}>
              <Square className="size-3.5" />
              停下
            </Button>
          ) : (
            <Button size="sm" disabled={sending} onClick={ask}>
              {sending ? <Loader2 className="size-3.5 animate-spin" /> : <Send className="size-3.5" />}
              问
            </Button>
          )}
        </div>
      </div>
      {reviewing && overview.data && (
        <CorrectionDialog
          target={{ Kind: reviewing.target.kind, ID: reviewing.target.id }}
          base={overview.data.Version}
          draft={{
            type: reviewing.type,
            ops: proposedOps(reviewing),
            reason: reviewing.reason,
            evidence: reviewing.evidence ?? [],
            revokes: reviewing.revokes,
            assistedBy: id,
          }}
          onClose={() => setReviewing(undefined)}
        />
      )}
    </>
  )
}

/**
 * How the answer is going, while it is answered: what the assistant is doing,
 * for how long, and how long since it last did anything; or that the
 * connection to the service is lost, so that silence is not taken for either.
 */
function AnswerStatus({ turn, connected }: { turn: Turn; connected: boolean }) {
  // Times of this browser's clock: the service's may differ.
  const [since] = useState(() => Date.now())
  const [now, setNow] = useState(since)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(timer)
  }, [])
  const quiet = now - since
  const elapsed = Date.parse(turn.last) - Date.parse(turn.asked) + quiet
  if (!connected) {
    return (
      <p className="flex items-center gap-1.5 rounded-md border border-destructive/40 bg-destructive/5 px-2 py-1.5 text-xs text-destructive">
        <WifiOff className="size-3.5 shrink-0" />
        和服务的连接断了，正在重连；助理还在服务那边答，连上后接着显示。
      </p>
    )
  }
  const { tools } = doing(turn)
  return (
    <p className="flex items-center gap-1.5 rounded-md border bg-muted/40 px-2 py-1.5 text-xs text-muted-foreground">
      <Loader2 className="size-3.5 shrink-0 animate-spin text-primary" />
      <span className="min-w-0 truncate font-medium text-foreground">{tools.length > 0 ? `在查 ${tools.join("、")}` : "在想"}</span>
      <span className="ml-auto shrink-0 tabular-nums">
        已 {duration(elapsed)}
        {quiet >= 10_000 && ` · 上一步 ${duration(quiet)}前`}
      </span>
    </p>
  )
}

/** A span of milliseconds in words, to the second. */
function duration(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000))
  return s < 60 ? `${s} 秒` : `${Math.floor(s / 60)} 分 ${s % 60} 秒`
}

/** What the question carries of what is in view, in words. */
function describe(c: Question["context"]): string {
  const parts = [c.version === undefined ? "最新版本" : `历史版本 v${c.version}`]
  if (c.selected) parts.push(`选中 ${c.selected.id}`)
  else if (c.focus) parts.push(`以 ${c.focus} 为中心`)
  for (const s of [c.domain, c.index, c.concept]) if (s) parts.push(s)
  return parts.join(" · ")
}

function StepView({ step, onReview }: { step: Step; onReview: (p: Proposed) => void }) {
  if (step.kind === "text") {
    return (
      <div className="answer mr-4 rounded-lg border bg-background px-3 py-2">
        <Markdown remarkPlugins={[remarkGfm]}>{step.text}</Markdown>
      </div>
    )
  }
  if (step.kind === "tool") {
    return (
      <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
        <Wrench className="size-3" />
        {step.name}
        <span className="truncate font-mono">{JSON.stringify(step.input)}</span>
        {step.error && <span className="text-destructive">（失败）</span>}
      </p>
    )
  }
  const p = step.proposal
  return (
    <div className="mr-4 space-y-1.5 rounded-lg border border-amber-300 bg-amber-50/60 px-3 py-2">
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge variant="outline">提议：{correctionTypeLabels[p.type] ?? p.type}纠正</Badge>
        <span className="text-xs">
          {kindLabels[p.target.kind] ?? p.target.kind} <ObjectLink kind={p.target.kind} id={p.target.id} />
        </span>
      </div>
      <p>{p.reason}</p>
      <p className="text-xs text-muted-foreground">{p.ops.map((o) => o.verb).join("、")}</p>
      <Button size="sm" onClick={() => onReview(p)}>
        检查并提交
      </Button>
      <p className="text-xs text-muted-foreground">提议不会自己生效：你检查、提交后才经 Knowledge Runtime 生效。</p>
    </div>
  )
}
