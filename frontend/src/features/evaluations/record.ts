// An Evaluation's record as it is watched (backend/oversight/agenttrace,
// served by backend/host under /api/evaluations): its events, taken in their
// places, and how what is watched stands. Field names are the record's.

import type { State } from "@/features/taskboard/board"

/** One event of the record, as backend/oversight/agenttrace.Event has it. */
export interface TraceEvent {
  seq: number
  evaluation?: string
  space?: string
  collaboration?: string
  round?: string
  agent?: string
  kind: string
  data?: string
  time: string
}

/** How the record stands, as the service says. */
export type RecordState = "none" | "live" | "complete" | "incomplete" | "unreadable"

/** The events taken so far: in their places from 1, and whether a place was skipped. */
export interface Taken {
  events: TraceEvent[]
  /** The place of an event that came before those before it had: the stream is to be resumed from the last taken. */
  gap?: number
  /** Why an event was refused: it is of another Evaluation. */
  foreign?: string
}

export const nothingTaken: Taken = { events: [] }

/** The place of the last event taken in order: what a stream is resumed after. */
export const lastTaken = (taken: Taken): number => taken.events.length

/**
 * Takes ev, of the Evaluation id, into taken: only the next in place is
 * taken; one already taken is dropped; one past the next is a gap, taken
 * not, to be resumed from the last taken. An event naming another
 * Evaluation is refused; one naming none, as records written before events
 * named theirs, is the Evaluation's whose record it is.
 */
export function take(taken: Taken, id: string, ev: TraceEvent): Taken {
  if (ev.evaluation !== undefined && ev.evaluation !== "" && ev.evaluation !== id) {
    return { ...taken, foreign: `event ${ev.seq} is of Evaluation ${ev.evaluation}, not ${id}` }
  }
  const next = taken.events.length + 1
  if (ev.seq < next) return taken
  if (ev.seq > next) return { ...taken, gap: ev.seq }
  return { events: [...taken.events, ev] }
}

/** What is said of where the Evaluation stands, from the Task Board alone. */
export function evaluationLabel(state: State): string {
  switch (state) {
    case "registered":
      return "已登记"
    case "handed-over":
      return "已转交"
    case "running":
      return "进行中"
    case "answered":
      return "已回答，判分中"
    case "scored":
      return "已判分"
    case "unscored":
      return "已回答（无判分）"
    case "failed":
      return "失败"
  }
}

/** Whether the Task Board is done with the Evaluation: the overview is followed until it is. */
export const evaluationOver = (state: State): boolean => state === "scored" || state === "unscored" || state === "failed"

/** What is said of the record: never whether the Evaluation succeeded, which is the board's to say. */
export function recordLabel(state: RecordState, evaluation: State): string {
  switch (state) {
    case "none":
      return evaluationOver(evaluation) ? "这次回答没有留下记录" : "等待记录建立"
    case "live":
      return "记录中"
    case "complete":
      return "记录完整"
    case "incomplete":
      return "记录不完整"
    case "unreadable":
      return "记录不可读"
  }
}
