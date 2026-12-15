import source from '../architecture.drawio?raw'

// A domain may hold other domains (contains) besides its own objects (nodes).
export const regions = [
  // The evaluation domain, as the original's evaluation lane: the two runtimes it runs tasks in.
  { id: 'evaluation', name: 'Evaluation', contains: ['agents', 'knowledge'], nodes: [], deck: [0.525, -0.22, 0.6, 14.55, 13.1] },
  {
    id: 'knowledge', name: 'Knowledge Runtime', nodes: ['9', '42', '45', '29', '28'], deck: [4.2, 0, 0.6, 6.6, 12.5],
    groups: [
      { id: 'semantic-layer', name: '语义知识层', nodes: ['42'], deck: [4.45, 0.12, -2.7, 5.42, 2.9] },
      { id: 'production-layer', name: '知识产出层', cell: '35', nodes: ['45', '29', '28'], deck: [4.45, 0.12, 3.05, 5.42, 5.25] },
    ],
  },
  {
    id: 'agents', name: 'Agent Runtime', nodes: ['7', '48', '39', '44', '19', '17'], deck: [-3.4, 0, 0.6, 6.1, 12.5],
    groups: [
      { id: 'task-agents', name: '任务处理', nodes: ['48'], deck: [-5.1, 0.12, -0.85, 2.5, 1.5] },
      { id: 'semantic-organization', name: '语义组织层', nodes: ['39'], deck: [-2, 0.12, -3.4, 2.5, 1.5] },
      { id: 'worker-groups', name: 'Worker 运行组', cell: '63', nodes: ['44', '19', '17'], deck: [-2.9, 0.12, 3.05, 3.05, 5.25] },
    ],
  },
  // Its own domain, like 组件管理: the two human monitors, and the record layer that probes them.
  { id: 'oversight', name: '人类监控域', nodes: ['36', '32', '57'], deck: [0.4, 0, -10.95, 13.4, 4.3] },
  // Its own domain: where external test tasks of every type come in, and the board that hands them on.
  { id: 'entry', name: '外部测试任务域', nodes: ['52', '58'], deck: [-10.1, 0, -3.95, 6.6, 3.2] },
  { id: 'components', name: '组件管理', nodes: ['22', '24', '25', '26', '27'], deck: [-11, 0, 3.5, 4.65, 5.7],
    groups: [{ id: 'component-objects', name: '组件对象', nodes: ['24', '25', '26', '27'] }] },
  // Its own domain, after evaluation: records from Evaluation and from oversight are packed into
  // Skills, and a human decides on the portable package.
  { id: 'packaging', name: '封装产出域', nodes: ['49', '53'], deck: [3.6, 0, 10.9, 9, 3.4] },
]

// [x, elevation, depth]. The three worker/output pairs share their depths.
const nodeSpecs = {
  7: ['Agent Runtime', [-5.5, 0.35, -5.25], '运行容器'],
  9: ['Knowledge Runtime', [3.4, 0.35, -5.25], '运行容器'],
  17: ['Worker group n', [-2.9, 0.2, 5], 'Worker · Production'],
  19: ['其他 Worker group', [-2.9, 0.2, 3.05], 'Worker · Production'],
  22: ['组件管理', [-10.6, 0.2, 1.5], '对象容器'],
  24: ['Agent harness', [-12, 0.2, 3.5], '组件对象'],
  25: ['Prompt 管理', [-10, 0.2, 3.5], '组件对象'],
  26: ['Collaboration', [-12, 0.2, 5.4], '组件对象'],
  27: ['Workspace', [-10, 0.2, 5.4], '组件对象'],
  28: ['Work n', [4.2, 0.2, 5], '知识产出'],
  29: ['其他产出', [4.2, 0.2, 3.05], '知识产出'],
  32: ['Knowledge Control Plane', [4.4, 0.2, -11.75], '人类监控'],
  36: ['Agent 行为追踪', [-3.6, 0.2, -11.75], '人类监控'],
  39: ['Semantic Agents', [-2, 0.2, -3.4], '语义组织 · 按任务类型执行'],
  42: ['语义知识', [4.6, 0.3, -2.7], '语义域、本体、索引、节点、关系、证据'],
  44: ['Worker group 1', [-2.9, 0.2, 1.1], 'Worker · Production'],
  45: ['Work 1', [4.2, 0.2, 1.1], '知识产出'],
  48: ['Task Agents', [-5.1, 0.2, -0.85], '问数、任务追踪、任务派发'],
  49: ['Producer', [1.6, 0.2, 10.9], '封装 Skills'],
  52: ['外部测试任务', [-11.8, 0.2, -4.15], '按任务类型组织'],
  53: ['人工决定 / 可移植包', [5.6, 0.2, 10.9], '人工决定'],
  57: ['人类行为记录层', [0.4, 0.2, -9.7], '探针 · 记录对象'],
  58: ['Task Board', [-8.4, 0.2, -4.15], '人类监控 / 任务入口'],
}

const descriptions = {
  7: 'Agent Runtime 承载 Task Agents、Semantic Agents 和 Worker。它向行为追踪平面上报观测，并接收纠正动作。',
  9: 'Knowledge Runtime 包含语义知识层和知识产出层。语义知识与人类知识控制平面形成观测、纠正的闭环。',
  24: '每个 Agent 有自己的记忆管理。',
  42: '语义知识空间的六类核心对象：Semantic Domain、Ontology、Semantic Index、Node、Relation、Evidence。Index 保存组织状态（子 Index 与 Node 引用、语义范围、覆盖概念、未解决问题、统计、版本），不存全文；Evidence 记录来源、位置、原文引用或哈希与来源版本，支持追溯和重新验证。',
  44: 'Production 任务：从原始材料产出候选节点、证据引用、初始分类提案和不确定性，只需遵守 Node Contract，不需要了解整个知识库结构。',
  19: 'Production 任务：从原始材料产出候选节点、证据引用、初始分类提案和不确定性，只需遵守 Node Contract，不需要了解整个知识库结构。',
  17: 'Production 任务：从原始材料产出候选节点、证据引用、初始分类提案和不确定性，只需遵守 Node Contract，不需要了解整个知识库结构。',
  39: '组装出的一种语义 Agent，承担语义组织层（Layer 2）的工作。它能执行分类、归并、关联、抽象四种组织任务；做哪一种不在组装时固定，由派发来的任务决定：任务带着各自的输入、输出提案契约和提示词（来自 Prompt 管理）。',
  48: 'Task Agents 从 Knowledge Runtime 读取知识，用于问数、任务追踪和选择合适的任务派发。',
  49: 'Producer 在打包时将人类行为记录封装为 Skills，随后交给人决定是否产出可移植包。',
  52: '外部测试集按任务类型组织，任务类型必填。',
  57: '人类行为记录层是一个探针：记录人在 Agent 行为追踪和 Knowledge Control Plane 上的观察与纠正，不干扰它们。',
}

const xml = new DOMParser().parseFromString(source, 'text/xml')
const cells = [...xml.querySelectorAll('mxCell')]
const text = (cell) => {
  const template = document.createElement('template')
  template.innerHTML = cell?.getAttribute('value') ?? ''
  return template.content.textContent.replace(/\s+/g, ' ').trim()
}
export const modules = Object.fromEntries(regions.flatMap((region) =>
  region.nodes.map((id) => {
    const [name, position, kind] = nodeSpecs[id]
    const original = text(cells.find((cell) => cell.id === id))
    return [id, { id, region: region.id, name, position, kind, original, detail: descriptions[id] }]
  }),
))

export const relationshipTypes = {
  oversight: { label: '观测与纠正', color: '#ffe600' },
  knowledge: { label: '语义与产出', color: '#ffdc72' },
  task: { label: '任务与组装', color: '#e0e0df' },
  package: { label: '记录与封装', color: '#f0be56' },
}

const relationSpecs = {
  2: ['oversight', '上报运行观测', 'Agent 行为追踪接收 Agent Runtime 的运行观测。'],
  4: ['oversight', '发回运行纠正', 'Agent 行为追踪把纠正动作发回 Agent Runtime。'],
  6: ['package', '交付 Agent 运行记录', 'Agent Runtime 将运行记录交给 Producer。'],
  8: ['package', '交付人类行为记录', '人类行为记录层将记录交给 Producer，在打包时封装成 Skills。'],
  11: ['task', '组装运行组', '组件管理提供 harness、prompt、协作和 workspace，经「组装 Agents」动作组装出第 1 个 Worker 运行组。'],
  12: ['task', '组装运行组', '组件管理提供 harness、prompt、协作和 workspace，经「组装 Agents」动作组装出第 n 个 Worker 运行组。'],
  13: ['task', '组装语义 Agent', '组件管理提供 harness、prompt、协作和 workspace，经「组装 Agents」组装出一种语义 Agent。它执行哪种组织任务不在组装时固定，由派发时的任务契约决定。'],
  14: ['task', '组装任务执行者', '组件管理提供 harness、prompt、协作和 workspace，经「组装 Agents」动作组装出负责问数、任务追踪与派发的 Agent。'],
  16: ['knowledge', '生成对应产出', '第 n 个 Worker 运行组对应自己的知识产出 Work n。'],
  18: ['knowledge', '生成各自产出', '中间各个 Worker 运行组分别对应各自的知识产出。'],
  30: ['oversight', '上报知识观测', '知识控制平面观察语义域、本体、节点和关系所在的语义知识对象。'],
  33: ['oversight', '发回知识纠正', '知识控制平面把纠正动作发回语义知识对象。'],
  43: ['knowledge', '提交组织结果', 'Semantic Agents 把分类、归并、关联和抽象任务的结果以提案形式提交，更新子 Index，必要时更新父 Index。'],
  46: ['knowledge', '生成对应产出', '第 1 个 Worker 运行组对应自己的知识产出 Work 1。'],
  47: ['task', '派发测试任务', 'Task Agents 在 Worker 运行组中选择合适的运行组，把任务派发给它。'],
  50: ['task', '转交外部任务', 'Task Board 把外部测试任务交给 Evaluation 内的 Task Agents。'],
  51: ['task', '提交外部测试任务', '不同类型的外部测试任务通过 Task Board 进入系统。'],
  54: ['knowledge', '回流知识', 'Semantic Agents 执行组织任务时，从 Knowledge Runtime 读取相关的 Semantic Index、Ontology 和 Taxonomy 作为依据。'],
  68: ['knowledge', '提交候选节点', '知识产出层的候选节点连同证据引用、初始分类提案和不确定性，交给 Semantic Agents 做分类、归并和关联。'],
  70: ['knowledge', '触发递归组织', '语义知识的 Index 状态按事件和阈值创建下一轮组织任务：新增节点达到阈值、未分类节点积累、重复候选增多、提出新概念、Index 较大变化、证据来源更新、发现跨域关系。任务分四种类型，同一个 Semantic Agent 都能执行。满足终止条件即停止：Schema 完整、主要节点已分类且未解决项有记录、重要关系已验证、语义范围可稳定描述、没有重大冲突、没有产生需要继续拆分的新结构。', [
    { name: 'Classification · 分类', detail: '把候选节点映射到现有语义空间（Domain、Taxonomy、Concept）。不匹配时可提出新概念，但不能直接修改 Ontology。' },
    { name: 'Consolidation · 归并', detail: '处理重复、同义、矛盾和过于细碎的节点。相似不代表相同：保留来源与证据，用 equivalent_to、supports 等关系连接，而不是直接删除。' },
    { name: 'Relationship · 关联', detail: '识别节点之间的关系（supports、contradicts、depends_on、governed_by 等），关系可以跨 Domain，独立建模。' },
    { name: 'Abstraction · 抽象', detail: '把下层结构组织成更高层的语义结构并更新 Index 摘要。不只是把摘要再总结一次，需要下钻子节点引用和证据重新判断。' },
  ]],
  55: ['knowledge', '读取知识', 'Task Agents 从 Knowledge Runtime 读取知识，用于问数、任务追踪和派发。'],
  59: ['package', '探针记录人工观察与纠正', '人类行为记录层以探针方式记录人在 Agent 行为追踪上的观察与纠正，不干扰追踪和纠正本身。'],
  61: ['package', '探针记录人工观察与纠正', '人类行为记录层以探针方式记录人在 Knowledge Control Plane 上的观察与纠正，不干扰观测和纠正本身。'],
  56: ['package', '提交 Skills 供人工决定', 'Producer 封装 Skills 后提交给人，由人决定是否按外部测试任务类型产出可移植包。'],
}

// A vertex labelled "action: …" in the original is an action, not an object: it never gets a
// position of its own. Each edge into it and each edge out of it fold into one relation that
// carries the action, from the object it acts with to the object it produces.
const actionPrefix = /^action\s*[:：]\s*/i
const actionNames = { 15: '组装 Agents' }
const actions = Object.fromEntries(cells
  .filter((cell) => cell.getAttribute('vertex') === '1' && actionPrefix.test(text(cell)))
  .map((cell) => [cell.id, { id: cell.id, name: actionNames[cell.id] ?? text(cell).replace(actionPrefix, ''), original: text(cell) }]))

const edges = cells.filter((cell) => cell.getAttribute('edge') === '1')
const edgeLabel = (edge) => text(cells.find((cell) => cell.getAttribute('parent') === edge.id && cell.getAttribute('vertex') === '1'))

// A group the original draws as a frame of its own is an endpoint too: an edge to the frame is a
// relation with the whole group, as Task Agents dispatching to whichever Worker group fits.
const groupByCell = Object.fromEntries(regions.flatMap((region) => region.groups ?? [])
  .filter(({ cell }) => cell).map(({ id, cell }) => [cell, id]))
const endpoint = (cell) => groupByCell[cell] ?? cell

export const connections = edges.flatMap((edge) => {
  const from = endpoint(edge.getAttribute('source'))
  const to = endpoint(edge.getAttribute('target'))
  if (actions[to]) return []
  // A relation that creates tasks names their types: what the task carries, not who runs it.
  const [type, verb, detail, tasks = null] = relationSpecs[edge.id]
  const read = edge.id === '55'
  if (actions[from]) {
    return edges.filter((input) => input.getAttribute('target') === from).map((input) => ({
      id: `${input.id}-${edge.id}`, from: endpoint(input.getAttribute('source')), to, type, verb, detail, read, tasks, action: actions[from],
    }))
  }
  // An edge the original itself names an action ("correct action") is one too, without a vertex.
  const label = edgeLabel(edge)
  const action = /\baction\b/i.test(label) ? { id: edge.id, name: label, original: label } : null
  // A "probe" edge records what passes without taking part in it.
  const probe = /\bprobe\b/i.test(label)
  return [{ id: edge.id, from, to, type, verb, detail, read, tasks, action, probe }]
})

// The ontology markers of one object: actions it takes part in, links to other objects, and
// where what it holds comes from. A read relation keeps the original's direction of knowledge.
// A relation with a group is a relation with each object in it.
export function markersOf(id) {
  const self = new Set([id])
  const entry = (relation) => {
    const outgoing = covers(self, relation.from)
    return { relation, other: outgoing ? relation.to : relation.from, outgoing }
  }
  const touching = connections.filter(({ from, to }) => covers(self, from) || covers(self, to))
  return {
    actions: touching.filter(({ action }) => action).map(entry),
    links: touching.filter(({ action }) => !action).map(entry),
    comesFrom: [...new Set(connections.filter(({ to }) => covers(self, to)).map(({ from }) => from))],
  }
}

export const groups = regions.flatMap((region) => region.groups ?? [])
export const scopes = [...regions, ...groups]

const nodesOf = (scope) => [...scope.nodes, ...(scope.contains ?? []).flatMap((id) => nodesOf(scopes.find((s) => s.id === id)))]

export const modulesInScope = (scope) => {
  if (scope === 'all') return null
  const region = scopes.find(({ id }) => id === scope)
  return new Set(region ? nodesOf(region) : [scope])
}

// Whether a relation endpoint (an object, or a group as a whole) falls among these objects.
export const covers = (ids, id) => ids.has(id) || [...modulesInScope(id)].some((node) => ids.has(node))

// Everything a relation can end at: the objects, and the groups the original frames, by their deck.
export const places = {
  ...modules,
  ...Object.fromEntries(groups.filter(({ cell }) => cell).map(({ id, name, deck: [x, , z] }) => [id, { id, name, position: [x, 0.2, z] }])),
}
