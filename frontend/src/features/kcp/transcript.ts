import type { RunEvent } from "@/api/types"
import type { Kind, LoggedOp } from "@/features/kcp/api"
import { parseToolCall, parseToolResult, toolEventKind, toolResultEventKind } from "@/features/runs/tool-events"

// A conversation with the panel's assistant, read from its events: each
// question, and what the assistant said and did answering it.

/** A correction the assistant proposed, for the person to review and submit. */
export interface Proposed {
  type: string
  target: { kind: Kind; id: string }
  ops: { verb: string; op: unknown }[]
  reason: string
  evidence?: string[]
  revokes?: string
}

/** What happened while a question was answered, in order. */
export type Step =
  | { kind: "text"; text: string }
  | { kind: "tool"; id: string; name: string; input: unknown; error?: boolean; done: boolean }
  | { kind: "proposal"; id: string; proposal: Proposed }

/** A question and its answer so far. */
export interface Turn {
  id: string
  question: string
  steps: Step[]
  /** "running" while it is answered; then "succeeded", "failed", "cancelled" or "timed_out". */
  state: string
  /** Why the answer failed, if it did. */
  error?: string
  /** When it was asked, and when the last thing happened in it: times of the service's clock. */
  asked: string
  last: string
}

/** The tool by which the assistant proposes a correction, as its agent names it. */
const proposing = (name: string) => name === "kcp_propose_correction" || name.endsWith("__kcp_propose_correction")

/** The name a tool is known by on the panel, without its agent's prefix for the server. */
export const toolName = (name: string) => name.replace(/^mcp__kcp__/, "")

/**
 * The turns of a conversation from its events. A proposal counts once the
 * tool took it in; one the tool refused stays a failed tool call.
 */
export function transcript(events: RunEvent[]): Turn[] {
  const turns: Turn[] = []
  const byID = new Map<string, Turn>()
  for (const e of events) {
    let turn = byID.get(e.task)
    if (!turn) {
      turn = { id: e.task, question: "", steps: [], state: "running", asked: e.time, last: e.time }
      byID.set(e.task, turn)
      turns.push(turn)
    }
    turn.last = e.time
    if (e.kind === "question") {
      turn.question = e.data ?? ""
      turn.asked = e.time
    }
    else if (e.kind === "text" && e.data) turn.steps.push({ kind: "text", text: e.data })
    else if (e.kind === toolEventKind) {
      const call = parseToolCall(e.data)
      if (call) turn.steps.push({ kind: "tool", id: call.id, name: toolName(call.name), input: call.input, done: false })
    } else if (e.kind === toolResultEventKind) {
      const result = parseToolResult(e.data)
      const i = result ? turn.steps.findIndex((s) => s.kind === "tool" && s.id === result.id) : -1
      if (result && i >= 0) {
        const call = turn.steps[i] as Extract<Step, { kind: "tool" }>
        turn.steps[i] =
          proposing(call.name) && !result.error
            ? { kind: "proposal", id: call.id, proposal: call.input as Proposed }
            : { ...call, error: result.error, done: true }
      }
    } else if (e.kind.startsWith("state.") && e.kind !== "state.running") {
      turn.state = e.kind.slice("state.".length)
      if (e.data) turn.error = e.data
    }
  }
  return turns
}

/**
 * What the assistant is doing on a turn being answered: waiting on the tools it
 * called that have not answered yet, or else thinking (its model at work).
 */
export function doing(turn: Turn): { tools: string[] } {
  const waiting = turn.steps.filter((s) => s.kind === "tool" && !s.done) as Extract<Step, { kind: "tool" }>[]
  return { tools: waiting.map((s) => s.name) }
}

/** A proposal's operations as the correction dialog takes them. */
export const proposedOps = (p: Proposed): LoggedOp[] => p.ops.map((o) => ({ Verb: o.verb, Op: o.op }))
