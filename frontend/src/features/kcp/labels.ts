import type { Kind } from "@/features/kcp/api"

/** The kinds a person browses, in the order the panel offers them. */
export const browsed: Kind[] = [
  "domain",
  "concept",
  "relation_type",
  "index",
  "node",
  "relation",
  "evidence",
  "rule",
  "unresolved",
  "recheck",
]

export const kindLabels: Record<Kind, string> = {
  domain: "语义域",
  concept: "概念",
  relation_type: "关系类型",
  index: "索引",
  node: "节点",
  relation: "关系",
  evidence: "证据",
  evidence_link: "证据关联",
  rule: "规则",
  unresolved: "未解决项",
  recheck: "待 Agent 复核",
  data_source: "数据源",
}

const stateLabels: Record<string, string> = {
  active: "有效",
  invalidated: "已失效",
  unclassified: "未分类",
  classified: "已分类",
  merged: "已归并",
  revoked: "已撤销",
  open: "未处理",
  resolved: "已处理",
  dismissed: "不需处理",
  retired: "已退役",
}

export const stateLabel = (state: string) => stateLabels[state] ?? state

/** States that call for a look: what no longer holds, or is still open. */
export const attentionStates = new Set(["invalidated", "unclassified", "open", "revoked"])

export const statusLabels: Record<string, string> = {
  committed: "已生效",
  no_op: "无变化",
  rejected: "被拒",
  failed: "失败",
}

export const changeLabels: Record<string, string> = {
  created: "新增",
  modified: "修改",
  merged: "归并",
  invalidated: "失效",
}

export const requestKindLabels: Record<string, string> = {
  organization: "组织",
  correction: "人工纠正",
  baseline: "基线",
}

export const correctionTypeLabels: Record<string, string> = {
  classification: "分类",
  consolidation: "归并",
  relationship: "关联",
  abstraction: "抽象",
  ontology: "本体",
  evidence: "证据",
  verification: "验证状态",
  rule: "规则",
}

export const correctionStatusLabels: Record<string, string> = {
  effective: "生效",
  unchanged: "无变化",
  conflict: "冲突",
  refused: "被拒",
  failed: "失败",
  revoked: "已撤销",
}

export const runStateLabels: Record<string, string> = {
  running: "运行中",
  completed: "已完成",
  waiting: "等待中",
  forced: "强制结束",
}

const roleLabels: Record<string, string> = {
  semantic_agents: "Semantic Agents",
  human: "人",
  worker: "Worker",
  task_agents: "Task Agents",
}

export const roleLabel = (role: string) => roleLabels[role] ?? role

/**
 * The fields of an object of each kind that name other objects, and their
 * kinds: shown as links, so a person follows the layer from one object to the
 * next.
 */
export const references: Partial<Record<Kind, Record<string, Kind>>> = {
  concept: { Domain: "domain", Relations: "relation_type" },
  index: { Domain: "domain", Parent: "index", Concepts: "concept", Nodes: "node" },
  node: { Domain: "domain", Concept: "concept", MergedInto: "node", DerivedFrom: "node" },
  relation: { Type: "relation_type", From: "node", To: "node", Basis: "node" },
  evidence_link: { Evidence: "evidence", Node: "node", Relation: "relation" },
  unresolved: { Index: "index" },
  rule: { Apart: "node" },
}

export const exitReasonLabels: Record<string, string> = {
  no_progress: "没有进展",
  layers: "层数用尽",
  rounds: "轮次用尽",
  time: "时间用尽",
  tokens: "Token 用尽",
  cancelled: "被取消",
  failed: "失败",
  abandoned: "被放弃",
}
