// Knowledge Control Plane's API (backend/host /api/kcp, over oversight/kcp),
// whose reads are also those of an Evaluation's layer, under its own path.
// Its answers carry Knowledge Runtime's objects as Knowledge Runtime keeps
// them, so field names follow Go's: ID, Kind, State... A list Go leaves empty
// may come as null.

import { queryOptions, useQuery } from "@tanstack/react-query"

import { ApiError, request } from "@/api/client"
import { type KcpSource, recordsUntil, useSource } from "@/features/kcp/source"
import type { State as TaskState } from "@/features/taskboard/board"

export type Kind =
  | "domain"
  | "concept"
  | "relation_type"
  | "index"
  | "node"
  | "relation"
  | "evidence"
  | "evidence_link"
  | "rule"
  | "unresolved"
  | "recheck"
  | "data_source"

export type Scope = "domain" | "index" | "concept"

export interface Caller {
  Role: string
  Name: string
}

export interface Ref {
  Kind: Kind
  ID: string
}

/** A semantic object as Knowledge Runtime keeps it; its fields depend on its kind. */
export type SemanticObject = Record<string, unknown>

/** An object as it is listed. */
export interface Item {
  Kind: Kind
  ID: string
  Label: string
  Domain?: string
  State: string
  Object: SemanticObject
}

export interface Listing {
  Version: number
  Items: Item[]
}

export interface Backlogged {
  New: number
  Changes: number
  Running: string
  Runs: number
  Last: string
  Version: string
}

export interface Overview {
  Version: number
  Ontology: number
  Objects: Partial<Record<Kind, Record<string, number>>>
  Domains: { ID: string; Name: string; Description: string }[] | null
  Unresolved: number
  Rechecks: number
  Backlog: Backlogged
  Runs: Record<string, number>
  Corrections: Record<string, number>
  /** The version current once the backlog, runs and corrections were read: Version, unless the layer kept moving. */
  Now: number
}

/** A field of a worker's work: the source it was read from, and where in which version. */
export interface WorkField {
  Source: string
  Type: string
  Name: string
  Locator?: string
  Version: string
}

export interface Candidate {
  ID: string
  Kind: string
  Statement: string
  Fields: WorkField[] | null
  Proposal?: string
  Uncertainty?: string
}

export interface TracedSource {
  Work: string
  Worker: string
  Task: string
  Candidate: Candidate
}

export interface EvidenceLink {
  ID: string
  Evidence: string
  Node?: string
  Relation?: string
  Stance: "supports" | "contradicts"
  Degree?: string
  State: string
}

export interface Evidence {
  ID: string
  Source: { Work: string; Candidate: string }
  Field: { Source: string; Name: string }
  Type: string
  Location?: string
  Quote?: string
  Hash?: string
  SourceVersion: string
  Validity: string
  Access: string
  SourceNow?: string
  SourceChanges?: number
  State: string
}

export interface TracedEvidence {
  Link: EvidenceLink
  Evidence: Evidence
  Field: WorkField
}

export interface SemanticNode {
  ID: string
  Domain: string
  Kind: string
  Statement: string
  State: string
  Verification?: string
  Concept?: string
  MergedInto?: string
}

export interface Trace {
  Node: SemanticNode
  Merged: SemanticNode[] | null
  Sources: TracedSource[] | null
  DerivedFrom: Trace[] | null
  Evidence: TracedEvidence[] | null
}

export interface RelationTrace {
  Relation: { ID: string; Type: string; From: string; To: string; State: string }
  Evidence: TracedEvidence[] | null
  From: Trace
  To: Trace
}

export interface Unresolved {
  ID: string
  Index: string
  Kind: string
  Subjects: Ref[] | null
  Note: string
  State: string
  Basis?: string
}

export interface Change {
  ID: number
  Version: number
  Request: string
  Kind: Kind
  Object: string
  Type: "created" | "modified" | "merged" | "invalidated"
  Before: unknown
  After: unknown
}

export interface Organization {
  Children: string[] | null
  Open: Unresolved[] | null
  Unresolved: Unresolved[] | null
  Stats: { Nodes: number; Unclassified: number; Open: number }
}

export interface Recheck {
  ID: string
  Kind: Kind
  Object: string
  Causes: string[] | null
  Paths: string[][] | null
  Direct: boolean
  Impacts: number
  State: string
  Outcome?: string
}

export interface Detail extends Item {
  Version: number
  Trace?: Trace
  RelationTrace?: RelationTrace
  Relations?: Item[]
  Members?: Item[]
  Links?: { Link: EvidenceLink; To: Item }[]
  Organization?: Organization
  Recheck?: Recheck
  History: Change[]
}

/** An operation, by verb and fields, as Knowledge Runtime logs it. */
export interface LoggedOp {
  Verb: string
  Op: unknown
}

export type RequestStatus = "committed" | "no_op" | "rejected" | "failed"

export interface ChangeRequest {
  ID: string
  Kind: "organization" | "correction" | "baseline"
  Caller: Caller
  Run?: string
  Key?: string
  Base: number
  Reason?: string
  Evidence?: string[]
  Correction?: { Type: string; Target: Ref; Revokes?: string }
  Ops: LoggedOp[] | null
  Submitted: string
  Status: RequestStatus
  Version: number
  Result?: string
  Conflicted?: boolean
}

export interface Proposal {
  Request: ChangeRequest
  Changes: Change[] | null
}

export interface Diff {
  Version: number
  Proposals: Proposal[]
  More: boolean
}

export interface CorrectionRecord {
  ID: string
  Actor: Caller
  Run?: string
  Type: string
  Target: Ref
  Revokes?: string
  Base: number
  Result: number
  Reason: string
  Evidence?: string[]
  Ops: LoggedOp[] | null
  Changes: Change[] | null
  Status: string
  RevokedBy?: string
  Detail?: string
}

export interface RunRecord {
  ID: string
  Previous: string
  Generation: number
  Revision: number
  Started: string
  State: string
  Layers: { Number: number; Started: string; Closed: boolean; Ended: string; Decision: Record<string, unknown> }[] | null
  Stalled: number
  Exit: { State: string; Reason: string; Detail: string; Version: string; Unresolved: unknown[] | null }
}

export interface Contract {
  Ops: LoggedOp[]
  Invalidates?: Kind[]
}

export interface Receipt {
  Request: ChangeRequest
  Changes: Change[] | null
  Replayed: boolean
}

/** A person's correction, as the control plane takes it. */
export interface Correction {
  Person: string
  Key: string
  Type: string
  Target: Ref
  Revokes: string
  Base: number
  Reason: string
  Evidence: string[]
  Ops: LoggedOp[]
}

/** What a person did on the control plane, as Human Behavior Trace takes it (backend/oversight/trace). */
export interface TraceEvent {
  id: string
  actor: string
  plane: "kcp"
  kind: "observed" | "investigated" | "corrected" | "rule-added" | "revoked"
  target: { kind: string; id: string; version?: number }
  context?: { kind: string; id: string; version?: number }[]
  reason: { stated: boolean; text?: string }
  result?: { kind: string; id: string; version?: number }
  at: string
}

export type EdgeKind = "relation" | "classified" | "merged" | "derived"

/** A node or a concept of a graph; Key is unique in the graph, IDs only within a kind. */
export interface Vertex {
  Key: string
  Kind: Kind
  ID: string
  Label: string
  State: string
  Domain?: string
  NodeKind?: string
  Verification?: string
}

export interface Edge {
  Kind: EdgeKind
  ID?: string
  From: string
  To: string
  Label?: string
  State?: string
}

export interface Graph {
  Version: number
  Vertices: Vertex[]
  Edges: Edge[]
  Truncated: boolean
}

/** A graph of a scope, or around a node (focus) up to depth steps; not both. */
export interface GraphQuery {
  version?: number
  domain?: string
  index?: string
  concept?: string
  focus?: string
  depth?: number
  limit?: number
}

/** Whether the panel's assistant can answer, and if not why; the model it runs on. */
export interface AssistantStatus {
  available: boolean
  reason?: string
  model?: string
}

/** A conversation with the panel's assistant, as it is listed. */
export interface Conversation {
  id: string
  person: string
  created: string
  questions: number
  answering: boolean
}

/** A question to the assistant, with what the person had in view. */
export interface Question {
  text: string
  context: {
    version?: number
    focus?: string
    domain?: string
    index?: string
    concept?: string
    selected?: { kind: string; id: string }
  }
}

/**
 * Whose semantic layer is looked at from an Evaluation, and how it stands. Its
 * submission's tasks share it, so version, where it is now, is not what the
 * Evaluation's own task led to.
 */
export interface Layer {
  evaluation: string
  submission: string
  submission_name: string
  task: string
  state: TaskState
  /** Whether a task of the submission is not over: the layer may move on. */
  going: boolean
  layer: "none" | "empty" | "ready" | "unreadable"
  problem?: string
  version: number
  /** The version the Evaluation's answer was decided on, 0 for an empty layer; null if no record says. */
  answer_read: number | null
}

export interface ObjectsQuery {
  kind: Kind
  version?: number
  domain?: string
  index?: string
  concept?: string
  q?: string
}

export interface DiffQuery {
  run?: string
  status?: string
  from?: number
  until?: number
  kind?: string
  object?: string
  type?: string
  limit?: number
}

/** The query string of params, leaving out those not given. */
function query(params: Record<string, string | number | undefined>): string {
  const search = new URLSearchParams()
  for (const [name, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") search.set(name, String(value))
  }
  const text = search.toString()
  return text ? `?${text}` : ""
}

/** Reads at path of the API, until signal says it is no longer wanted. */
const read = <T>(path: string, signal: AbortSignal) => request<T>("GET", path, undefined, undefined, signal)

export const kcpApi = {
  contracts: () => request<Record<string, Contract>>("GET", "/kcp/contracts"),
  correct: (c: Correction) => request<Receipt>("POST", "/kcp/corrections", c),
  record: (e: TraceEvent) => request<void>("POST", "/trace/events", e),
  assistant: () => request<AssistantStatus>("GET", "/kcp/assistant"),
  conversations: (person: string) => request<Conversation[]>("GET", `/kcp/assistant/conversations${query({ person })}`),
  startConversation: (person: string) => request<Conversation>("POST", "/kcp/assistant/conversations", { person }),
  ask: (id: string, q: Question) => request<{ question: number }>("POST", `/kcp/assistant/conversations/${encodeURIComponent(id)}/questions`, q),
  stopAnswer: (id: string) => request<void>("POST", `/kcp/assistant/conversations/${encodeURIComponent(id)}/cancel`, {}),
  /** The URL of a conversation's event stream: everything said and done in it, then each new event. */
  conversationEventsURL: (id: string) => `/api/kcp/assistant/conversations/${encodeURIComponent(id)}/events`,
}

// What is read at the latest version is read again every few seconds, so a
// person sees the layer change while runs go on; an earlier version never
// changes, and is read once.
const live = 5000
const every = (version: number | undefined) => (version === undefined ? live : false)

/**
 * What was read last, shown while what is asked now is read: of the same
 * source only, one layer never shown as another; and beside a version chosen
 * of an Evaluation's layer, nothing read later than it, unless bound by it too.
 */
const previousOf =
  <T extends { Version: number }>(source: KcpSource, version: number | undefined) =>
  (previous: T | undefined, query: { queryKey: readonly unknown[] } | undefined): T | undefined => {
    if (!previous || query?.queryKey[1] !== source.key) return undefined
    const until = recordsUntil(source, version)
    if (until === undefined || previous.Version <= until) return previous
    const last = query.queryKey[3] as ObjectsQuery & DiffQuery
    return (last.version ?? last.until) === until ? previous : undefined
  }

/** What is read of a source: each under the source's key, and dropped when no longer looked at. */
export const kcpReads = {
  /**
   * How an Evaluation's layer stands: only an Evaluation's source has it. Read
   * again while it may move on, or could not be read; not once the service
   * says there is no such Evaluation.
   */
  layer: (s: KcpSource) =>
    queryOptions({
      queryKey: ["kcp", s.key, "layer"],
      queryFn: ({ signal }) => read<Layer>(s.api, signal),
      refetchInterval: ({ state: { data, error } }) => {
        if (error) return error instanceof ApiError && error.status === 404 ? false : live
        return data?.going === false && data.layer !== "unreadable" ? false : live
      },
    }),
  overview: (s: KcpSource) =>
    queryOptions({
      queryKey: ["kcp", s.key, "overview"],
      queryFn: ({ signal }) => read<Overview>(`${s.api}/overview`, signal),
      refetchInterval: live,
    }),
  objects: (s: KcpSource, q: ObjectsQuery) =>
    queryOptions<Listing>({
      queryKey: ["kcp", s.key, "objects", q],
      queryFn: ({ signal }) => read<Listing>(`${s.api}/objects${query({ ...q })}`, signal),
      refetchInterval: every(q.version),
      placeholderData: previousOf(s, q.version),
    }),
  // The ID goes in the query, where any string comes back exactly.
  object: (s: KcpSource, kind: Kind, id: string, version?: number) =>
    queryOptions({
      queryKey: ["kcp", s.key, "object", kind, id, version],
      queryFn: ({ signal }) => read<Detail>(`${s.api}/object${query({ kind, id, version })}`, signal),
      refetchInterval: every(version),
    }),
  // Proposals keep coming at a version without moving it on (refused ones,
  // ones that changed nothing), so a diff is read again whatever it is bounded by.
  diff: (s: KcpSource, q: DiffQuery) =>
    queryOptions<Diff>({
      queryKey: ["kcp", s.key, "diff", q],
      queryFn: ({ signal }) => read<Diff>(`${s.api}/diff${query({ ...q })}`, signal),
      refetchInterval: live,
      placeholderData: previousOf(s, q.until),
    }),
  graph: (s: KcpSource, q: GraphQuery) =>
    queryOptions<Graph>({
      queryKey: ["kcp", s.key, "graph", q],
      queryFn: ({ signal }) => read<Graph>(`${s.api}/graph${query({ ...q })}`, signal),
      refetchInterval: every(q.version),
      placeholderData: previousOf(s, q.version),
    }),
  runs: (s: KcpSource) =>
    queryOptions({
      queryKey: ["kcp", s.key, "runs"],
      queryFn: ({ signal }) => read<RunRecord[]>(`${s.api}/runs`, signal),
      refetchInterval: live,
    }),
  corrections: (s: KcpSource) =>
    queryOptions({
      queryKey: ["kcp", s.key, "corrections"],
      queryFn: ({ signal }) => read<CorrectionRecord[]>(`${s.api}/corrections`, signal),
      refetchInterval: live,
    }),
}

export const useKcpOverview = () => useQuery(kcpReads.overview(useSource()))
export const useKcpObjects = (q: ObjectsQuery, enabled = true) => useQuery({ ...kcpReads.objects(useSource(), q), enabled })
export const useKcpObject = (kind: Kind, id: string, version?: number) => useQuery(kcpReads.object(useSource(), kind, id, version))
export const useKcpDiff = (q: DiffQuery) => useQuery(kcpReads.diff(useSource(), q))
export const useKcpGraph = (q: GraphQuery, enabled = true) => useQuery({ ...kcpReads.graph(useSource(), q), enabled })
export const useKcpRuns = () => useQuery(kcpReads.runs(useSource()))
export const useKcpCorrections = () => useQuery(kcpReads.corrections(useSource()))

// The contracts and the assistant are the service's own layer's alone.
export const useKcpContracts = () =>
  useQuery({ queryKey: ["kcp", "contracts"], queryFn: kcpApi.contracts, staleTime: Infinity })
export const useKcpAssistant = () => useQuery({ queryKey: ["kcp", "assistant"], queryFn: kcpApi.assistant, staleTime: 30_000 })
export const useConversations = (person: string) =>
  useQuery({ queryKey: ["kcp", "assistant", "conversations", person], queryFn: () => kcpApi.conversations(person), enabled: !!person })
