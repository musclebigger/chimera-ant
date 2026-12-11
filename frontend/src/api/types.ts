// Types of the backend API (backend/host). Field names follow its JSON.

export type Access = "read" | "write"

/** Access to a path in a tree: the workspace, or the warehouses. */
export interface Grant {
  path: string
  access: Access
}

export interface Policy {
  files?: Grant[]
  /** Access to other instances' warehouses; each path names a whole warehouse. */
  warehouses?: Grant[]
  delegate_to?: string[]
  max_children?: number
  max_depth?: number
}

export interface HarnessSpec {
  kind: string
  credential: string
  model: string
  options?: Record<string, string>
  prompt?: string[]
  /** The instance's own warehouse, where its agent keeps what it builds up across runs. */
  warehouse?: string
  policy: Policy
}

export interface Spec {
  workspace: string
  concurrency?: number
  max_attempts?: number
  harnesses: Record<string, HarnessSpec>
}

export type AssemblyStatus = "draft" | "published"

export interface Assembly {
  id: string
  name: string
  status: AssemblyStatus
  created_at: string
  updated_at: string
  published_at?: string
  spec: Spec
  /** The prompt fragments frozen on publishing, by name. */
  fragments?: Record<string, string>
}

export interface Kind {
  options: string[]
}

export type TaskState =
  | "unknown"
  | "queued"
  | "running"
  | "paused"
  | "settling"
  | "succeeded"
  | "failed"
  | "timed_out"
  | "cancelled"

export interface Change {
  path: string
  kind: "added" | "modified" | "deleted"
  /** Whether before and after are included (text files up to 1 MiB). */
  text: boolean
  before?: string
  after?: string
}

export interface TestRun {
  id: string
  assembly: string
  harness: string
  input: string
  state: TaskState
  output: string
  error?: string
  changes: Change[]
  /** What the agents put in the warehouses, which start empty in every test run; paths start with the warehouse name. */
  warehouse_changes: Change[]
  started_at: string
  ended_at?: string
}

export interface RunEvent {
  task: string
  kind: string
  data?: string
  time: string
}

export interface Fragment {
  name: string
  text: string
}
