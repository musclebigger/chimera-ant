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
}

export interface HarnessSpec {
  kind: string
  credential: string
  model: string
  options?: Record<string, string>
  /** What the instance does, for the instances it works with. */
  description?: string
  prompt?: string[]
  /** The instance's own warehouse, where its agent keeps what it builds up across runs. */
  warehouse?: string
  policy: Policy
}

export type CollaborationType = "solo" | "supervisor" | "hierarchy" | "swarm" | "group_chat" | "bus" | "custom"

/** A topic of a bus: who may publish to it, and who is woken by what is published. */
export interface TopicSpec {
  publishers: string[]
  subscribers: string[]
}

/** How the instances work together: a type, and the structure it is built from. */
export interface CollaborationSpec {
  /** Empty while the assembly has none yet. */
  type: CollaborationType | ""
  /** The instance the user's input goes to; optional for custom. */
  entry?: string
  /** For hierarchy: every instance's superior, but the root's. */
  parents?: Record<string, string>
  /** For swarm and custom: whom each instance may hand over to (swarm) or contact (custom). */
  links?: Record<string, string[]>
  /** For bus, by name. */
  topics?: Record<string, TopicSpec>
}

export interface Spec {
  /** How many rounds of a collaboration may run at once. */
  concurrency?: number
  /** How many times the agents of one collaboration may run in all. */
  max_rounds?: number
  collaboration: CollaborationSpec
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

/** The state of a test run, and of a round of its collaboration (which cannot time out on its own). */
export type RunState = "unknown" | "running" | "succeeded" | "failed" | "timed_out" | "cancelled"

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
  /** The absolute path of the directory the run copied. */
  workspace: string
  /** The instance the input went to. */
  harness: string
  input: string
  state: RunState
  output: string
  error?: string
  changes: Change[]
  /** What the agents put in the warehouses, which start empty in every test run; paths start with the warehouse name. */
  warehouse_changes: Change[]
  started_at: string
  ended_at?: string
}

export interface RunEvent {
  /** The run's ID for an event of its collaboration, a round's ID for an event of the round. */
  task: string
  /** The agent taking the round, for an event of a round. */
  agent?: string
  kind: string
  data?: string
  time: string
}

/** The kind of event a collaboration emits whenever one of its A2A tasks changes state. */
export const a2aEventKind = "a2a.status"

/** The data of an a2a.status event: an A2A TaskStatusUpdateEvent. */
export interface A2AStatusUpdate {
  taskId: string
  contextId: string
  status: {
    state: string
    message?: { messageId: string; parts: { text?: string }[] }
  }
  /** The sender and the recipient of the status message, "" being the user, and on a bus its topic. */
  metadata: { from: string; to: string; topic?: string }
}

export interface Fragment {
  name: string
  text: string
}
