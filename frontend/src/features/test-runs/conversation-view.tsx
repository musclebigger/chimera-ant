import type { ComponentProps } from "react"

import { Badge } from "@/components/ui/badge"
import type { ConversationMessage, MessageState } from "@/features/test-runs/conversation"

/** How each message is labelled, by what it did to its task. */
const messageStates: Record<MessageState, { label: string; variant: ComponentProps<typeof Badge>["variant"] }> = {
  working: { label: "消息", variant: "outline" },
  completed: { label: "完成", variant: "default" },
  "input-required": { label: "追问", variant: "secondary" },
  failed: { label: "失败", variant: "destructive" },
}

const party = (name: string) => (name === "" ? "用户" : name)

/** The messages the user and the agents exchanged in a test run, in order. */
export function ConversationView({ messages }: { messages: ConversationMessage[] }) {
  if (messages.length === 0) {
    return <p className="text-sm text-muted-foreground">还没有消息。</p>
  }
  return (
    <ol className="space-y-3">
      {messages.map((m) => (
        <li key={m.id} className="space-y-1.5 rounded-md border p-3">
          <div className="flex items-center gap-2 text-sm">
            <span className="font-mono">{party(m.from)}</span>
            <span className="text-muted-foreground">→</span>
            <span className="font-mono">{party(m.to)}</span>
            <Badge variant={messageStates[m.state].variant}>{messageStates[m.state].label}</Badge>
            {m.topic && <span className="font-mono text-xs text-muted-foreground">话题 {m.topic}</span>}
          </div>
          <p className="text-sm whitespace-pre-wrap">{m.text || "（空）"}</p>
        </li>
      ))}
    </ol>
  )
}
