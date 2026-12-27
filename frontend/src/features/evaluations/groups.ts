import type { TraceEvent } from "./record"

export interface Fact {
  event: TraceEvent
  round: number
  task?: string
  worker?: string
  collaboration?: string
  detail?: string
}
export interface Round {
  id: string
  agent: string
  state?: string
  events: TraceEvent[]
}
export interface Collaboration {
  id: string
  first: number
  state?: string
  rounds: Round[]
  events: TraceEvent[]
}
export interface Space {
  id: string
  collaborations: Collaboration[]
  stages: Fact[]
  tasks: { id: string; facts: Fact[] }[]
}
export interface Groups {
  spaces: Space[]
  answer: TraceEvent[]
}

/** Facts are emitted by Task Agents, not inferred from collaboration IDs. */
export function parseFact(event: TraceEvent): Fact | undefined {
  if (event.space !== "task-agents" || !event.kind.startsWith("taskagents.") || event.collaboration) return
  try {
    const f = JSON.parse(event.data ?? "") as Partial<Omit<Fact, "event">> | null
    if (!f || !Number.isInteger(f.round) || (f.round ?? 0) < 1) return
    return {
      event, round: f.round!,
      task: typeof f.task === "string" ? f.task : undefined,
      worker: typeof f.worker === "string" ? f.worker : undefined,
      collaboration: typeof f.collaboration === "string" ? f.collaboration : undefined,
      detail: typeof f.detail === "string" ? f.detail : undefined,
    }
  } catch { return }
}

/** Keep record order and source identities. Empty source fields are unknown, never guessed. */
export function groupEvents(events: TraceEvent[]): Groups {
  const spaces = new Map<string, Space>()
  const collaborations = new Map<Space, Map<string, Collaboration>>()
  const rounds = new Map<Collaboration, Map<string, Round>>()
  const tasks = new Map<Space, Map<string, { id: string; facts: Fact[] }>>()
  const answer: TraceEvent[] = []
  for (const event of events) {
    if (!event.space && (event.kind === "answer.started" || event.kind === "answer.ended")) {
      answer.push(event)
      continue
    }
    const spaceID = event.space ?? ""
    let space = spaces.get(spaceID)
    if (!space) {
      space = { id: spaceID, collaborations: [], stages: [], tasks: [] }
      spaces.set(spaceID, space)
      collaborations.set(space, new Map())
      tasks.set(space, new Map())
    }
    const fact = parseFact(event)
    if (fact) {
      if (!fact.task) space.stages.push(fact)
      else {
        const group = tasks.get(space)!
        let task = group.get(fact.task)
        if (!task) {
          task = { id: fact.task, facts: [] }
          space.tasks.push(task)
          group.set(task.id, task)
        }
        task.facts.push(fact)
      }
      continue
    }
    const collaborationID = event.collaboration ?? ""
    const group = collaborations.get(space)!
    let collaboration = group.get(collaborationID)
    if (!collaboration) {
      collaboration = { id: collaborationID, first: event.seq, rounds: [], events: [] }
      group.set(collaborationID, collaboration)
      space.collaborations.push(collaboration)
      rounds.set(collaboration, new Map())
    }
    const state = event.kind.startsWith("state.") ? event.kind.slice(6) : undefined
    if (!event.round && !event.agent) {
      collaboration.events.push(event)
      if (state) collaboration.state = state
      continue
    }
    const roundID = event.round ?? ""
    const agent = event.agent ?? ""
    const key = JSON.stringify([roundID, agent])
    const byRound = rounds.get(collaboration)!
    let round = byRound.get(key)
    if (!round) {
      round = { id: roundID, agent, events: [] }
      byRound.set(key, round)
      collaboration.rounds.push(round)
    }
    round.events.push(event)
    if (state) round.state = state
  }
  return { spaces: [...spaces.values()], answer }
}

export const spaceLabel = (space: string) =>
  ({ "task-agents": "Task Agents", workers: "Worker", semantic: "Semantic Agents", "": "身份未知" })[space] ?? space

export const factLabel = (kind: string) =>
  ({ decided: "决定", building: "等待首次构建", built: "首次构建放行", dispatched: "派发", reported: "汇报", returned: "退回再做", accepted: "验收", dropped: "放弃", failed: "出错" })[kind.slice("taskagents.".length)] ?? kind
