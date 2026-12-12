import { type A2AStatusUpdate, a2aEventKind, type RunEvent } from "@/api/types"

/** What a message did to the A2A task it belongs to. */
export type MessageState = "working" | "completed" | "input-required" | "failed"

/** A message between the user and an agent, or between two agents, in a collaboration. */
export interface ConversationMessage {
  id: string
  /** The A2A task the message belongs to. */
  task: string
  /** The sender and the recipient; "" is the user. */
  from: string
  to: string
  /** On a bus, the topic the message was published to. */
  topic?: string
  state: MessageState
  text: string
  time: string
}

const states: Record<string, MessageState> = {
  TASK_STATE_WORKING: "working",
  TASK_STATE_COMPLETED: "completed",
  TASK_STATE_INPUT_REQUIRED: "input-required",
  TASK_STATE_FAILED: "failed",
}

/**
 * The messages of a test run's collaboration, in order. A collaboration that
 * ran again after an interruption reports its earlier messages again, with the
 * same IDs; each message is kept once.
 */
export function conversation(runID: string, events: RunEvent[]): ConversationMessage[] {
  const seen = new Set<string>()
  const out: ConversationMessage[] = []
  for (const event of events) {
    if (event.task !== runID || event.kind !== a2aEventKind || !event.data) continue
    const update = parse(event.data)
    const state = update && states[update.status.state]
    const message = update?.status.message
    if (!update || !state || !message || seen.has(message.messageId)) continue
    seen.add(message.messageId)
    out.push({
      id: message.messageId,
      task: update.taskId,
      from: update.metadata.from,
      to: update.metadata.to,
      topic: update.metadata.topic,
      state,
      text: message.parts.map((part) => part.text ?? "").join(""),
      time: event.time,
    })
  }
  return out
}

function parse(data: string): A2AStatusUpdate | undefined {
  try {
    return JSON.parse(data) as A2AStatusUpdate
  } catch {
    return undefined
  }
}

/** How the user's task stands: the state of the last message to the user, if any. */
export function answerState(messages: ConversationMessage[]): MessageState | undefined {
  return messages.findLast((m) => m.to === "")?.state
}
