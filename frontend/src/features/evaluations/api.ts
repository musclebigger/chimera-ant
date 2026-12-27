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

export const overviewURL = (id: string) => "/api/evaluations/" + encodeURIComponent(id)
export const eventsURL = (id: string, after: number) => overviewURL(id) + "/events" + (after ? "?after=" + after : "")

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
