import type { CollaborationSpec, CollaborationType, TopicSpec } from "@/api/types"

// How the instances of an assembly work together: the types of collaboration
// with their rules, the structure each is built from, and what follows from
// it. The backend checks the same rules; these pure edits keep a structure
// valid as far as they can, and the readiness check reports the rest.

/** What a topic may be called. */
export const topicName = /^[a-z0-9_.-]+$/

export interface CollaborationTypeInfo {
  label: string
  /** How the agents work together, in a sentence. */
  summary: string
  /** The rules its structure follows. */
  rules: string[]
  /** What the entry is called in it. */
  entryLabel: string
  /** The instances a new assembly of the type starts with. */
  starter: string[]
}

export const collaborationTypes: Record<CollaborationType, CollaborationTypeInfo> = {
  solo: {
    label: "单 agent",
    summary: "一个 agent 独立完成任务，直接回答用户。",
    rules: ["只有一个实例", "它可以完成任务，也可以向用户追问"],
    entryLabel: "agent",
    starter: ["agent"],
  },
  supervisor: {
    label: "主控",
    summary: "一个主控把任务拆给 worker，收齐结果再决定下一步，可以反复派活、打回修改。",
    rules: [
      "一个主控，其余实例都是 worker，至少一个 worker",
      "主控可以联系所有 worker；worker 不能联系任何人，只能把结果或追问交回主控",
      "用户的输入交给主控",
    ],
    entryLabel: "主控",
    starter: ["lead", "worker-1", "worker-2"],
  },
  hierarchy: {
    label: "层级",
    summary: "像组织架构一样逐级派活，每个上级只管自己的直接下属。",
    rules: [
      "组成一棵树：除了树根，每个实例都有一个上级，上级关系不能绕成环",
      "上级可以联系自己的直接下属，下属把结果或追问交回上级",
      "用户的输入交给树根",
    ],
    entryLabel: "树根",
    starter: ["lead", "manager", "worker"],
  },
  swarm: {
    label: "接力",
    summary: "同一时刻只有一个 agent 在干活，按交接关系把任务转交下去，最后完成的那个回答用户。",
    rules: [
      "至少两个实例",
      "只能转交任务，不能派活；每个实例只能转交给它连着的实例",
      "从入口出发，沿交接关系必须能到达每个实例",
    ],
    entryLabel: "入口",
    starter: ["triage", "specialist"],
  },
  group_chat: {
    label: "群聊",
    summary: "所有 agent 共享一段对话，由主持人决定下一个谁发言，最后由主持人回答用户。",
    rules: [
      "一个主持人，其余实例都是成员，至少一个成员",
      "主持人每轮把发言权交给一个成员；成员发言时能听到自己上次发言以来大家说的话",
      "用户的输入交给主持人",
    ],
    entryLabel: "主持人",
    starter: ["moderator", "member-1", "member-2"],
  },
  bus: {
    label: "总线",
    summary: "agent 往话题上发布消息，订阅了话题的 agent 被唤醒处理；按波次推进，没人再发布时由入口回答用户。",
    rules: [
      "至少一个话题，每个话题至少有一个发布者和一个订阅者，话题名只用 a-z、0-9、_、. 和 -",
      "入口必须能发布到某个话题；其他实例都要订阅某个话题，否则永远不会运行",
      "发布者收不到自己发布的消息",
    ],
    entryLabel: "入口",
    starter: ["lead", "worker"],
  },
  custom: {
    label: "自定义",
    summary: "不套用固定结构，逐个指定谁能联系谁。",
    rules: ["联系关系完全由你指定，实例不能联系自己", "默认入口可选：不选，就在每次测试运行时指定"],
    entryLabel: "默认入口",
    starter: ["agent-1", "agent-2"],
  },
}

/** The types, in the order they are offered. */
export const typeOrder: CollaborationType[] = ["solo", "supervisor", "hierarchy", "swarm", "group_chat", "bus", "custom"]

/** A valid structure of the given type for the instances, the first being the entry. */
export function structure(type: CollaborationType, names: string[]): CollaborationSpec {
  const [entry, ...others] = names
  switch (type) {
    case "hierarchy":
      return { type, entry, parents: Object.fromEntries(others.map((n) => [n, entry])) }
    case "swarm":
      return {
        type,
        entry,
        links: Object.fromEntries([[entry, others], ...others.map((n) => [n, [entry]])]),
      }
    case "bus":
      return {
        type,
        entry,
        topics: {
          tasks: { publishers: [entry], subscribers: others },
          results: { publishers: others, subscribers: [entry] },
        },
      }
    case "custom":
      return { type, links: {} }
    default:
      return { type, entry }
  }
}

/** Switches to another type, keeping the instances and the entry, if any. */
export function changeType(c: CollaborationSpec, type: CollaborationType, names: string[]): CollaborationSpec {
  const ordered = c.entry && names.includes(c.entry) ? [c.entry, ...names.filter((n) => n !== c.entry)] : names
  return structure(type, ordered)
}

/** Makes name the entry; in a hierarchy, the old root goes under it, keeping one tree. */
export function setEntry(c: CollaborationSpec, name: string): CollaborationSpec {
  if (c.type !== "hierarchy") return { ...c, entry: name || undefined }
  const parents = { ...c.parents }
  delete parents[name]
  if (c.entry && c.entry !== name) parents[c.entry] = name
  return { ...c, entry: name, parents }
}

export function setParent(c: CollaborationSpec, child: string, parent: string): CollaborationSpec {
  return { ...c, parents: { ...c.parents, [child]: parent } }
}

/** Lets from hand over to, or contact, to — or no longer. */
export function setLink(c: CollaborationSpec, from: string, to: string, on: boolean): CollaborationSpec {
  const current = c.links?.[from] ?? []
  const next = on ? [...current.filter((n) => n !== to), to] : current.filter((n) => n !== to)
  return { ...c, links: { ...c.links, [from]: next } }
}

export function addTopic(c: CollaborationSpec, name: string): CollaborationSpec {
  return { ...c, topics: { ...c.topics, [name]: { publishers: [], subscribers: [] } } }
}

export function removeTopic(c: CollaborationSpec, name: string): CollaborationSpec {
  const topics = { ...c.topics }
  delete topics[name]
  return { ...c, topics }
}

/** Adds name to, or removes it from, the publishers or the subscribers of a topic. */
export function setTopicMember(
  c: CollaborationSpec,
  topic: string,
  side: keyof TopicSpec,
  name: string,
  on: boolean,
): CollaborationSpec {
  const t = c.topics?.[topic] ?? { publishers: [], subscribers: [] }
  const members = t[side].filter((n) => n !== name)
  return { ...c, topics: { ...c.topics, [topic]: { ...t, [side]: on ? [...members, name] : members } } }
}

/** Fits a new instance into the structure: under the root, linked to the entry, or as the entry if there is none. */
export function instanceAdded(c: CollaborationSpec, name: string): CollaborationSpec {
  if (!c.entry && c.type !== "" && c.type !== "custom") return setEntry(c, name)
  switch (c.type) {
    case "hierarchy":
      return c.entry ? setParent(c, name, c.entry) : c
    case "swarm":
      return c.entry ? setLink(setLink(c, c.entry, name, true), name, c.entry, true) : c
    default:
      return c
  }
}

/** Renames an instance wherever the structure refers to it. */
export function instanceRenamed(c: CollaborationSpec, from: string, to: string): CollaborationSpec {
  const rename = (n: string) => (n === from ? to : n)
  return mapNames(c, rename, (names) => names.map(rename))
}

/** Removes an instance wherever the structure refers to it; in a hierarchy its subordinates move up to its own superior. */
export function instanceRemoved(c: CollaborationSpec, name: string): CollaborationSpec {
  const next = mapNames(
    c,
    (n) => n,
    (names) => names.filter((n) => n !== name),
  )
  if (next.entry === name) delete next.entry
  if (next.parents) {
    const superior = next.parents[name]
    delete next.parents[name]
    for (const [child, parent] of Object.entries(next.parents)) {
      if (parent !== name) continue
      if (superior) next.parents[child] = superior
      else delete next.parents[child]
    }
  }
  if (next.links) delete next.links[name]
  return next
}

function mapNames(
  c: CollaborationSpec,
  one: (name: string) => string,
  many: (names: string[]) => string[],
): CollaborationSpec {
  const next: CollaborationSpec = { ...c }
  if (c.entry) next.entry = one(c.entry)
  if (c.parents) next.parents = Object.fromEntries(Object.entries(c.parents).map(([k, v]) => [one(k), one(v)]))
  if (c.links) next.links = Object.fromEntries(Object.entries(c.links).map(([k, v]) => [one(k), many(v)]))
  if (c.topics) {
    next.topics = Object.fromEntries(
      Object.entries(c.topics).map(([k, t]) => [k, { publishers: many(t.publishers), subscribers: many(t.subscribers) }]),
    )
  }
  return next
}

/** The part an instance plays, as shown next to its name; undefined when it has none of its own. */
export function roleOf(c: CollaborationSpec, name: string): string | undefined {
  if (c.type === "") return undefined
  if (name === c.entry) return collaborationTypes[c.type].entryLabel
  switch (c.type) {
    case "supervisor":
      return "worker"
    case "group_chat":
      return "成员"
    case "hierarchy":
      return c.parents?.[name] ? `上级：${c.parents[name]}` : undefined
    default:
      return undefined
  }
}

/** Whom each instance may contact, as the backend works it out from the structure. */
export function contactsOf(c: CollaborationSpec, names: string[]): Record<string, string[]> {
  const sorted = [...names].sort()
  switch (c.type) {
    case "supervisor":
    case "group_chat":
      return c.entry ? { [c.entry]: sorted.filter((n) => n !== c.entry) } : {}
    case "hierarchy": {
      const parents = c.parents ?? {}
      const out: Record<string, string[]> = {}
      for (const child of Object.keys(parents).sort()) {
        out[parents[child]] = [...(out[parents[child]] ?? []), child]
      }
      return out
    }
    case "swarm":
    case "custom":
      return { ...c.links }
    default:
      return {}
  }
}

/** One line of a structure's overview: who reaches whom, and how. */
export interface Edge {
  from: string
  to: string
  label: string
}

/** The structure as a list of edges, for an overview. */
export function edges(c: CollaborationSpec, names: string[]): Edge[] {
  if (c.type === "bus") {
    return Object.entries(c.topics ?? {}).flatMap(([topic, t]) =>
      t.publishers.flatMap((p) => t.subscribers.filter((s) => s !== p).map((s) => ({ from: p, to: s, label: `话题 ${topic}` }))),
    )
  }
  const label = c.type === "swarm" ? "转交" : c.type === "group_chat" ? "发言权" : "派活"
  return Object.entries(contactsOf(c, names)).flatMap(([from, tos]) => tos.map((to) => ({ from, to, label })))
}
