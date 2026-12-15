import type { ReactNode } from "react"

import type { RunEvent } from "@/api/types"
import { Badge } from "@/components/ui/badge"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { answerState, conversation } from "@/features/runs/conversation"
import { ConversationView } from "@/features/runs/conversation-view"
import { EventsView } from "@/features/runs/events-view"

/** A tab a kind of run adds between the conversation and what happened. */
export interface RunTab {
  value: string
  label: ReactNode
  content: ReactNode
}

/**
 * What every run shows, a test run or a deployment's task: the input, the
 * answer, why it failed, the messages the agents exchanged and what happened,
 * with the tabs of its kind in between.
 */
export function RunBody({
  runID,
  input,
  output,
  error,
  ended,
  events,
  tabs = [],
}: {
  /** The ID of the run's collaboration: its own events carry it. */
  runID: string
  input: string
  output: string
  error?: string
  ended: boolean
  events: RunEvent[]
  tabs?: RunTab[]
}) {
  const messages = conversation(runID, events)
  // While running, show what the agents have written so far.
  const liveText = events
    .filter((e) => e.kind === "text" && e.data)
    .map((e) => e.data)
    .join("\n\n")

  return (
    <div className="space-y-5">
      <Section title="任务">
        <Text>{input || "（空）"}</Text>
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
          <Text>{output || "（空）"}</Text>
        ) : liveText ? (
          <Text>{liveText}</Text>
        ) : (
          <p className="text-sm text-muted-foreground">运行中…</p>
        )}
      </Section>
      {error && (
        <Section title="错误">
          <Text className="bg-destructive/5 text-destructive">{error}</Text>
        </Section>
      )}
      <Tabs defaultValue="conversation">
        <TabsList>
          <TabsTrigger value="conversation">对话（{messages.length}）</TabsTrigger>
          {tabs.map((tab) => (
            <TabsTrigger key={tab.value} value={tab.value}>
              {tab.label}
            </TabsTrigger>
          ))}
          <TabsTrigger value="events">运行过程（{events.length}）</TabsTrigger>
        </TabsList>
        <TabsContent value="conversation" className="mt-3">
          <ConversationView messages={messages} />
        </TabsContent>
        {tabs.map((tab) => (
          <TabsContent key={tab.value} value={tab.value} className="mt-3">
            {tab.content}
          </TabsContent>
        ))}
        <TabsContent value="events" className="mt-3">
          <EventsView events={events} />
        </TabsContent>
      </Tabs>
    </div>
  )
}

function Section({ title, children }: { title: ReactNode; children: ReactNode }) {
  return (
    <div className="space-y-1.5">
      <div className="flex items-center gap-2 text-sm font-medium">{title}</div>
      {children}
    </div>
  )
}

function Text({ className, children }: { className?: string; children: ReactNode }) {
  return (
    <pre className={`max-h-96 overflow-auto rounded-md bg-muted p-3 text-sm whitespace-pre-wrap ${className ?? ""}`}>
      {children}
    </pre>
  )
}
