// The Task Board's records (backend/entry/taskboard, served by backend/host
// under /api/taskboard): every submission, and where each of its tasks is.
// Field names are the board's, snake_case.

/** Where a task is: registered, then handed over to an Evaluation, which ends it scored, unscored or failed. */
export type State = "registered" | "handed-over" | "running" | "answered" | "scored" | "unscored" | "failed"

export interface Task {
  /** Its directory in the submission; "." for a task submitted alone. */
  dir: string
  name: string
  task_type: string
  level?: string
  /** Whether it has a verifier. */
  scored: boolean
  state: State
  evaluation?: string
  answer?: string
  /** Set once scored. */
  reward?: number
  /** Why it failed. */
  reason?: string
  updated: string
}

export interface Submission {
  id: string
  seq: number
  name: string
  by: string
  at: string
  tasks: Task[]
}

export interface Board {
  /** Whether the board hands its tasks over to an Evaluation now. */
  evaluation: boolean
  /** In the order they came in, the earliest first. */
  submissions: Submission[]
}

/** The largest zip the board takes, in bytes. */
export const maxUpload = 256 << 20

const states: Record<State, { label: string; variant: "default" | "secondary" | "destructive" | "outline" }> = {
  registered: { label: "已登记", variant: "outline" },
  "handed-over": { label: "已转交", variant: "secondary" },
  running: { label: "进行中", variant: "secondary" },
  answered: { label: "已回答", variant: "secondary" },
  scored: { label: "已判分", variant: "default" },
  unscored: { label: "无判分", variant: "outline" },
  failed: { label: "失败", variant: "destructive" },
}

/** How a state is shown; one the board adds later is shown as it is named. */
export const stateOf = (state: State) => states[state] ?? { label: state, variant: "outline" as const }

/** Whether a task has ended: scored, unscored or failed. */
export const over = (state: State) => state === "scored" || state === "unscored" || state === "failed"

/**
 * Whether the board is still to change on its own: a task is handed over or
 * at its Evaluation, or registered while the board hands tasks over.
 */
export const changing = (board: Board) =>
  board.submissions.some((s) =>
    s.tasks.some((t) => (t.state === "registered" ? board.evaluation : !over(t.state))),
  )

/**
 * How often the board is read again, in milliseconds: often while it is to
 * change on its own, seldom else, so that what another submits shows too.
 */
export const refreshEvery = (board: Board) => (changing(board) ? 3000 : 30000)

/**
 * What a submission that did not end in a submission read back came to. The
 * board refuses one with a 4xx, before registering anything, saying why.
 * Anything else, a 5xx, a connection lost, an answer that cannot be read, may
 * come after the board registered it, which it does before it answers: whether
 * it did is unknown until the board is read.
 */
export const failureOf = (status: number | undefined): "refused" | "unknown" =>
  status !== undefined && status >= 400 && status < 500 ? "refused" : "unknown"

/** The query a zip is submitted with: who submits it, and its name, if given. */
export function submitQuery(by: string, name: string): string {
  const query = new URLSearchParams({ by: by.trim() })
  if (name.trim()) {
    query.set("name", name.trim())
  }
  return query.toString()
}
