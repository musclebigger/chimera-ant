// How the graph draws what it shows, shared by the graph and its legend so
// the two never say different things.

/** The node kinds: their color and shape, their name, and what they are. */
export const nodeKinds = {
  fact: { color: "#2563eb", shape: "ellipse", label: "Fact 事实", meaning: "从数据里读出的一条事实，比如「NL 有 2955 笔欺诈争议交易」。" },
  entity: { color: "#059669", shape: "round-rectangle", label: "Entity 实体", meaning: "一个具体的东西，比如商户 Crossfit_Hanna、字段 ip_country。" },
  claim: { color: "#d97706", shape: "diamond", label: "Claim 说法", meaning: "一个判断或结论，要靠证据支持，也可能被反驳。" },
  synthesis: { color: "#7c3aed", shape: "hexagon", label: "Synthesis 综合结论", meaning: "由几个节点推出的结论，能追溯到它依据的节点。" },
} as const

export type NodeKind = keyof typeof nodeKinds

export const conceptStyle = { fill: "#f1f5f9", border: "#334155" }

/** The marks a node's state and its place in what is being looked at leave on it. */
export const marks = [
  { selector: "node.s-unclassified", ring: "#0f172a", width: 2, dash: "3 2", fade: 1, label: "未分类", meaning: "还没归到任何概念下。" },
  { selector: "node.s-merged", ring: "#475569", width: 2, dash: "1 2", fade: 0.55, label: "已归并", meaning: "并进了另一个节点，沿点线箭头找到它。" },
  { selector: "node.s-invalidated", ring: "#94a3b8", width: 2, dash: "3 2", fade: 0.3, label: "已失效", meaning: "不再生效，只留作历史。" },
  { selector: "node.v-verified", ring: "#16a34a", width: 3, dash: "", fade: 1, label: "成立", meaning: "已验证成立。没有这层边框的是还没验证。" },
  { selector: "node.v-refuted", ring: "#dc2626", width: 4, dash: "", fade: 1, label: "被反驳", meaning: "Agent 或人判定它不成立。" },
] as const

/** The halos the graph puts around a node for the person looking at it. */
export const halos = [
  { selector: "node.focus", color: "#fbbf24", label: "中心", meaning: "图从这个节点展开。" },
  { selector: "node:selected", color: "#0ea5e9", label: "选中", meaning: "你点选的节点，它的邻居亮着，其余变淡。" },
  { selector: "node.highlight", color: "#f59e0b", label: "标出", meaning: "右侧选中的提案、纠正、运行或待处理项涉及的对象。" },
] as const

/** The kinds of edges: their line, and what they tie. */
export const edgeKinds = {
  relation: { color: "#64748b", dash: "", arrow: true, width: 2, label: "关系", meaning: "两个节点之间的语义关系，线上的字是关系类型，箭头指向关系的终点。" },
  classified: { color: "#cbd5e1", dash: "4 3", arrow: false, width: 1.5, label: "归类", meaning: "节点归在这个概念下。" },
  merged: { color: "#475569", dash: "1 3", arrow: true, width: 2.5, label: "归并到", meaning: "箭头从被归并的节点指向它并入的统一节点。" },
  derived: { color: "#7c3aed", dash: "4 3", arrow: true, width: 1.5, label: "依据", meaning: "箭头从综合结论指向它依据的节点。" },
} as const
