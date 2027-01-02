import { ApiError } from "@/api/client"
import type { State } from "@/features/taskboard/board"
import type { RecordState } from "./record"

export interface RecordView {
  state: RecordState
  events: number
  problem?: string
}
export interface EvaluationView {
  id: string
  submission: string
  task: string
  state: State
  reason?: string
  record: RecordView
}

const states = new Set<string>(["registered", "handed-over", "running", "answered", "scored", "unscored", "failed"])
const records = new Set<string>(["none", "live", "complete", "incomplete", "unreadable"])

export function isRecordView(value: unknown): value is RecordView {
  if (!value || typeof value !== "object") return false
  const v = value as Partial<RecordView>
  return typeof v.state === "string" && records.has(v.state) &&
    typeof v.events === "number" && Number.isSafeInteger(v.events) && v.events >= 0 &&
    (v.problem === undefined || typeof v.problem === "string")
}

/** The page an Evaluation is watched on. */
export const evaluationPage = (id: string) => "/evaluations/" + encodeURIComponent(id)
export const overviewURL = (id: string) => "/api/evaluations/" + encodeURIComponent(id)
export const eventsURL = (id: string, after: number) => overviewURL(id) + "/events" + (after ? "?after=" + after : "")

/**
 * Why the service refuses the event stream at url for good, undefined if it
 * does not: EventSource tells no HTTP status, so the stream is asked for once
 * more and let go at its answer. Only 400 and 404 refuse it for good; a
 * network failure or a failing server or proxy may pass.
 */
export async function streamRefusal(url: string, signal: AbortSignal): Promise<string | undefined> {
  const asked = new AbortController()
  const giveUp = () => asked.abort()
  signal.addEventListener("abort", giveUp, { once: true })
  if (signal.aborted) giveUp()
  try {
    const response = await fetch(url, { signal: asked.signal })
    if (response.status !== 400 && response.status !== 404) return undefined
    const body = await response.json().catch(() => null)
    return typeof body?.error === "string" ? body.error : response.status + " " + response.statusText
  } catch {
    return undefined
  } finally {
    signal.removeEventListener("abort", giveUp)
    asked.abort()
  }
}

export async function getEvaluation(id: string, signal: AbortSignal): Promise<EvaluationView> {
  const response = await fetch(overviewURL(id), { signal })
  const body = await response.json().catch(() => null)
  if (!response.ok) {
    throw new ApiError(response.status, typeof body?.error === "string" ? body.error : response.statusText)
  }
  if (body?.id !== id || typeof body.submission !== "string" || typeof body.task !== "string" ||
      !states.has(body.state) || !isRecordView(body.record) ||
      (body.reason !== undefined && typeof body.reason !== "string")) {
    throw new Error("观测接口没有返回这次 Evaluation 的有效概况")
  }
  return body as EvaluationView
}
