// A domain may hold other domains (contains) besides its own objects (nodes).
export const regions = [
  // The evaluation domain: the two runtimes it runs tasks in.
  { id: 'evaluation', name: 'Evaluation', contains: ['agents', 'knowledge'], nodes: [], deck: [0.525, -0.22, 0.6, 14.55, 13.1] },
  {
    id: 'knowledge', name: 'Knowledge Runtime', nodes: ['9', '42', '62', '63', '45', '29', '28'], deck: [4.2, 0, 0.6, 6.6, 12.5],
    groups: [
      { id: 'semantic-layer', name: '语义知识层', nodes: ['42'], deck: [4.45, 0.12, -2.7, 5.42, 2.9] },
      { id: 'production-layer', name: '知识产出层', nodes: ['45', '29', '28'], deck: [4.45, 0.12, 3.05, 5.42, 5.25] },
    ],
  },
  {
    id: 'agents', name: 'Agent Runtime', nodes: ['7', '48', '39', '44', '19', '17'], deck: [-3.4, 0, 0.6, 6.1, 12.5],
    groups: [
      { id: 'task-agents', name: '任务处理', nodes: ['48'], deck: [-5.1, 0.12, -0.85, 2.5, 1.5] },
      { id: 'semantic-organization', name: '语义组织层', nodes: ['39'], deck: [-2, 0.12, -3.4, 2.5, 1.5] },
      { id: 'worker-groups', name: 'Worker 运行组', nodes: ['44', '19', '17'], deck: [-2.9, 0.12, 3.05, 3.05, 5.25] },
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
  // In Knowledge Runtime, beside its two layers, of neither.
  62: ['Knowledge Runner', [3.1, 0.2, -0.45], '语义组织调度'],
  63: ['Semantic Change Log', [6.4, 0.2, -4.6], '语义变更日志'],
}

const descriptions = {
  7: 'Agent Runtime 承载 Task Agents、Semantic Agents 和 Worker。它向行为追踪平面上报观测，并接收纠正动作。',
  9: 'Knowledge Runtime 包含语义知识层和知识产出层。语义知识与人类知识控制平面形成观测、纠正的闭环。',
  24: '每个 Agent 有自己的记忆管理。',
  42: '语义知识空间的六类核心对象：Semantic Domain、Ontology、Semantic Index、Node、Relation、Evidence。Index 保存组织状态（子 Index 与 Node 引用、语义范围、覆盖概念、未解决问题、统计、版本），不存全文；Evidence 记录来源、位置、原文引用或哈希与来源版本，支持追溯和重新验证。每条语义都要能追到知识产出层的具体字段（如 明细账.科目代码、银行流水.交易金额、工商登记.联系电话），这些字段就是它的 evidence。语义状态只经变更请求改变：校验后原子提交，同时生成实际 Diff 和新版本，记入 Semantic Change Log。版本标识状态，变更日志记录变化的过程。',
  44: 'Production 任务：用外部测试任务包提供的查询接口和计算环境，从原始数据产出候选节点、证据引用、初始分类提案和不确定性，只需遵守 Node Contract，不需要了解整个知识库结构。',
  19: 'Production 任务：用外部测试任务包提供的查询接口和计算环境，从原始数据产出候选节点、证据引用、初始分类提案和不确定性，只需遵守 Node Contract，不需要了解整个知识库结构。',
  17: 'Production 任务：用外部测试任务包提供的查询接口和计算环境，从原始数据产出候选节点、证据引用、初始分类提案和不确定性，只需遵守 Node Contract，不需要了解整个知识库结构。',
  39: '组装出的一种语义 Agent，承担语义组织层（Layer 2）的工作。第 1 轮所有 Worker 都完成本轮任务、都验收写入（含返工）之后，它先参加一次，构建语义层；Task Agents 进入第 2 轮之前要等这次构建完成，才能问数；之后转为旁路，定时（如每 6 小时）或新增节点达到阈值（如 200 个）时才整理，主线不等它。它能执行分类、归并、关联、抽象四种组织任务；做哪一种不在组装时固定，由派发来的任务决定：任务带着各自的输入、输出提案契约和提示词（来自 Prompt 管理）。它的产出是变更请求，由 Knowledge Runtime 校验后原子生效；它不自己生成实际差异，也不直接写最终状态。',
  32: 'Knowledge Control Plane 是人看语义层的面板：每个概念、节点和关系都显示它对应知识产出层的哪些字段，作为 evidence；它只管语义，不管任务：任务的推进和结束只归 Task Agents 组。人在回路中观测，不是审批关口：Agent 的判断直接生效，系统不等人；人发现问题时才干预（驳回错误归并、补充规则），这些干预由探针记录。',
  48: 'Task Agents 从 Knowledge Runtime 读取知识，用于问数、任务追踪和选择合适的任务派发。每个 harness 有自己的记忆，可以连续问数；是否派发、派几个，由它按当前情况和可用的 Worker 判断。派发前最多问数多少轮，在组件管理里配置（例如 200 轮）。第 1 轮的任务全部完成后，它要先等 Semantic Agents 首次构建完语义层，才能进入第 2 轮问数。派发出去的任务，Worker 做完要回来汇报工作总结，由 Task Agents 验收：做够了才放行写入知识产出层，不够就退回补做。',
  49: 'Producer 在打包时将人类行为记录封装为 Skills，随后交给人决定是否产出可移植包。',
  52: '外部测试集按任务类型组织，任务类型必填。每个测试任务包带来自己的执行环境：数据源目录与字段字典、查询接口、弹性计算配额、访问权限和任务参数。组装出的 Agent 不内置这些。',
  57: '人类行为记录层是一个探针：记录人在 Agent 行为追踪和 Knowledge Control Plane 上的观察与纠正，不干扰它们。',
  62: 'Knowledge Runner 在 Knowledge Runtime 一侧调度语义组织：按触发启动一次 Semantic Run，把要组织的对象分层交给 Semantic Agents，层与层之间按实际生效的变化决定继续还是退出，受层数、轮数、时间和 Token 等上限约束。它不做语义判断，执行复用 Agent Runtime。',
  63: 'Semantic Change Log 是 Knowledge Runtime 下的逻辑组件，记录语义层的变化：Semantic Agents 和人工纠正提交的变更请求、每次原子提交前后比对出的实际 Diff，以及二者的关联和对应的版本。它不是语义层的核心对象，也不属于知识产出层，不会被当作知识再拿去组织；它为下一轮组织提供增量上下文。',
}

export const modules = Object.fromEntries(regions.flatMap((region) =>
  region.nodes.map((id) => {
    const [name, position, kind] = nodeSpecs[id]
    return [id, { id, region: region.id, name, position, kind, detail: descriptions[id] }]
  }),
))

// What 组件管理 must be given to assemble each agent: [name, meaning, example].
export const requiredParams = [
  {
    agent: 'Task Agents',
    params: [
      ['可用 Worker 运行组', '能调度的 Worker 运行组数量及其状态来源。每轮最多派出的任务数等于当时空闲的 Worker 数。', '6 个，状态来自 Agent Runtime'],
      ['问数上限', '每次派发前最多连续问数多少轮。是上限，不必问满；问一轮就能决定也可以。', '200 轮'],
      ['任务类型', '对应外部测试任务的 task type，决定加载哪套提示词和 Skills。', '财务审计'],
      ['记忆继承', '是否带入上一次运行的记忆和 Skills；做对照评测时可以关闭。', '首次不继承；第 2 次继承'],
      ['知识访问范围', '问数能读到哪些知识。', '本任务的语义层'],
    ],
  },
  {
    agent: 'Semantic Agents',
    params: [
      ['首次构建', '第 1 轮所有 Worker 都完成本轮任务、都验收写入（含返工）时触发，构建一次语义层。Task Agents 进入第 2 轮前要等它完成，才能开始问数；之后转为旁路。', '第 1 轮全部任务完成时'],
      ['定时整理周期', '构建之后，隔多久旁路整理一次，不管新增了多少节点。', '每 6 小时'],
      ['达量触发阈值', '未整理的节点累计到多少就触发一次整理。和定时周期哪个先到按哪个。', '200 个节点'],
      ['启用的任务类型', '允许执行的组织任务。', '分类、归并、关联、抽象'],
      ['Ontology 来源', '整理依据的 Ontology 从哪来。不预置：首次运行由它依据首轮产出起草，按它的判断直接生效，人只在观测发现问题时干预；带经验运行时，上次的概念和人的干预随 Skills 带入。', '首次：起草即生效；之后：随 Skills 带入'],
      ['单次整理上限', '一次整理最多处理多少节点，超出的留到下一次。', '2,000 个节点'],
    ],
  },
]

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
  '10-11': ['task', '组装运行组', '组件管理提供 harness、prompt、协作和 workspace，经「组装 Agents」动作组装出第 1 个 Worker 运行组。'],
  '10-12': ['task', '组装运行组', '组件管理提供 harness、prompt、协作和 workspace，经「组装 Agents」动作组装出第 n 个 Worker 运行组。'],
  '10-13': ['task', '组装语义 Agent', '组件管理提供 harness、prompt、协作和 workspace，经「组装 Agents」组装出一种语义 Agent。它执行哪种组织任务不在组装时固定，由派发时的任务契约决定。'],
  '10-14': ['task', '组装任务执行者', '组件管理提供 harness、prompt、协作和 workspace，经「组装 Agents」动作组装出负责问数、任务追踪与派发的 Agent。'],
  16: ['knowledge', '生成对应产出', '第 n 个 Worker 运行组对应自己的知识产出 Work n。任务隔离派发：这个 Worker 的工作总结单独验收，一通过就写入自己的产出位置，不等其他 Worker。'],
  18: ['knowledge', '生成各自产出', '中间各个 Worker 运行组分别对应各自的知识产出。任务隔离派发：每个 Worker 的工作总结单独验收，谁通过谁就写入自己的产出位置，不等其他 Worker。'],
  30: ['oversight', '上报知识观测', '知识控制平面观察语义域、本体、节点和关系所在的语义知识对象。'],
  33: ['oversight', '发回知识纠正', '知识控制平面把纠正动作发回语义知识对象。'],
  43: ['knowledge', '提交组织结果', 'Semantic Agents 把分类、归并、关联和抽象任务的结果作为变更请求提交给语义知识，经 Knowledge Runtime 校验后原子生效，更新子 Index，必要时更新父 Index；人在知识控制平面观测，发现问题再纠正。'],
  46: ['knowledge', '生成对应产出', '第 1 个 Worker 运行组对应自己的知识产出 Work 1。任务隔离派发：这个 Worker 的工作总结单独验收，一通过就写入自己的产出位置，不等其他 Worker。'],
  47: ['task', '派发测试任务', 'Task Agents 在 Worker 运行组中选择合适的运行组，把任务派发给它。任务隔离派发，一个 Worker 一题，并发执行。派发和汇报是双向的：派出去之后，Worker 要回来汇报工作总结。'],
  72: ['task', '汇报工作总结', '每个 Worker 做完就单独向 Task Agents 汇报，不等其他 Worker：执行了哪些查询、覆盖了哪些主体和期间、没覆盖什么、遇到什么问题，连同结果摘要。Task Agents 逐份验收，做够了就放行，这个 Worker 写入自己的产出位置；不够只退回这一份补做，其他 Worker 不受影响。做得好不好由 Task Agents 判断，不由 Worker 自己决定。'],
  50: ['task', '转交外部任务', 'Task Board 把外部测试任务交给 Evaluation 内的 Task Agents。'],
  51: ['task', '提交外部测试任务', '不同类型的外部测试任务通过 Task Board 进入系统。'],
  54: ['knowledge', '回流知识', 'Semantic Agents 执行组织任务时，从 Knowledge Runtime 读取已批准的 Ontology、Semantic Index 和 Taxonomy 作为依据。首次构建时 Knowledge Runtime 还是空的，Ontology 由 Semantic Agents 依据首轮产出起草并直接生效，回流从之后的旁路整理开始。'],
  68: ['knowledge', '触发旁路整理', '第 1 轮所有 Worker 都完成任务、都验收写入（含返工）后，节点一次交给 Semantic Agents 构建语义层；Task Agents 进入第 2 轮前等它完成。之后不再逐轮交：定时（如每 6 小时）或新增节点达到阈值（如 200 个）时，批量交给它旁路整理，连同证据引用、初始分类提案和不确定性。主线不等待整理完成。'],
  70: ['knowledge', '触发递归组织', '语义知识的 Index 状态按事件和阈值创建下一轮组织任务：新增节点达到阈值、未分类节点积累、重复候选增多、提出新概念、Index 较大变化、证据来源更新、发现跨域关系。任务分四种类型，同一个 Semantic Agent 都能执行。满足终止条件即停止：Schema 完整、主要节点已分类且未解决项有记录、重要关系已验证、语义范围可稳定描述、没有重大冲突、没有产生需要继续拆分的新结构。Semantic Agents 以 Semantic Change Log 里的实际差异作为增量上下文。', [
    { name: 'Classification · 分类', detail: '把候选节点映射到现有语义空间（Domain、Taxonomy、Concept）。不匹配时可提出新概念，但不能直接修改 Ontology。' },
    { name: 'Consolidation · 归并', detail: '处理重复、同义、矛盾和过于细碎的节点。相似不代表相同：保留来源与证据，用 equivalent_to、supports 等关系连接，而不是直接删除。' },
    { name: 'Relationship · 关联', detail: '识别节点之间的关系（supports、contradicts、depends_on、governed_by 等），关系可以跨 Domain，独立建模。' },
    { name: 'Abstraction · 抽象', detail: '把下层结构组织成更高层的语义结构并更新 Index 摘要。不只是把摘要再总结一次，需要下钻子节点引用和证据重新判断。' },
  ]],
  55: ['knowledge', '读取知识', 'Task Agents 从 Knowledge Runtime 读取知识，用于问数、任务追踪和派发。'],
  59: ['package', '探针记录人工观察与纠正', '人类行为记录层以探针方式记录人在 Agent 行为追踪上的观察与纠正，不干扰追踪和纠正本身。'],
  61: ['package', '探针记录人工观察与纠正', '人类行为记录层以探针方式记录人在 Knowledge Control Plane 上的观察与纠正，不干扰观测和纠正本身。'],
  56: ['package', '提交 Skills 供人工决定', 'Producer 封装 Skills 后提交给人，由人决定是否按外部测试任务类型产出可移植包。'],
  64: ['knowledge', '记录实际差异', '每次原子提交时，Knowledge Runtime 比对提交前后的语义状态，客观生成实际 Diff，连同对应的变更请求和版本记入 Semantic Change Log。失败或没有实际变化的请求只记结果，不生成 Diff 和版本。'],
  65: ['knowledge', '提供增量上下文', 'Semantic Change Log 把历次实际差异交给 Semantic Agents 作为增量上下文，用来确定下一轮受影响的对象和任务范围；变更日志本身不被当作知识再组织。'],
  66: ['knowledge', '调度语义组织', 'Knowledge Runner 启动一次 Semantic Run，把要组织的对象分层交给 Semantic Agents；一层结束时按实际生效的变化决定下一层，或者以完成、等待、强制退出结束。'],
}

// Every relation: [id, from, to, markers]. An endpoint is an object, or a group as a whole (an
// edge to a group holds for each object in it). Assembling is an action, not an object: it has no
// place of its own and rides on the relations from 组件管理 to what it assembles.
const assemble = { name: '组装 Agents' }
const correct = { name: 'correct action' }
const routes = [
  ['2', '7', '36'],
  ['4', '36', '7', { action: correct }],
  ['6', '7', '49'],
  ['8', '57', '49'],
  ['10-11', '22', '44', { action: assemble }],
  ['10-12', '22', '17', { action: assemble }],
  ['10-13', '22', '39', { action: assemble }],
  ['10-14', '22', '48', { action: assemble }],
  ['16', '17', '28'],
  ['18', '19', '29'],
  ['30', '42', '32'],
  ['33', '32', '42', { action: correct }],
  ['43', '39', '42'],
  ['46', '44', '45'],
  ['47', '48', 'worker-groups'],
  ['50', '58', '48'],
  ['51', '52', '58'],
  ['54', '9', '39'],
  // Task Agents read knowledge: the arrow keeps the direction knowledge flows.
  ['55', '9', '48', { read: true }],
  ['56', '49', '53'],
  // A probe records what passes without taking part in it.
  ['59', '36', '57', { probe: true }],
  ['61', '32', '57', { probe: true }],
  ['68', 'production-layer', '39'],
  ['70', '42', '39'],
  ['64', '42', '63'],
  ['65', '63', '39'],
  ['66', '62', '39'],
  ['72', 'worker-groups', '48'],
]

export const connections = routes.map(([id, from, to, marks = {}]) => {
  // A relation that creates tasks names their types: what the task carries, not who runs it.
  const [type, verb, detail, tasks = null] = relationSpecs[id]
  return { id, from, to, type, verb, detail, tasks, read: Boolean(marks.read), action: marks.action ?? null, probe: Boolean(marks.probe) }
})

// The ontology markers of one object: actions it takes part in, links to other objects, and
// where what it holds comes from. A read relation keeps the direction knowledge flows.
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

// Everything a relation can end at: the objects, and the groups, by their deck.
export const places = {
  ...modules,
  ...Object.fromEntries(groups.filter(({ deck }) => deck).map(({ id, name, deck: [x, , z] }) => [id, { id, name, position: [x, 0.2, z] }])),
}

// A relation must end at something the architecture has; catch a broken entry when the module loads.
for (const { id, from, to } of connections) {
  for (const end of [from, to]) {
    if (!places[end]) throw new Error(`Relation ${id} ends at ${end}, which the architecture lacks.`)
  }
}
