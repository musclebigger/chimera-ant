import { connections, groups, modules, regions, requiredParams } from './map'

// How far the code is along this blueprint, shown at /project (see Progress.jsx). It only reads the
// architecture in map.js. Every object has its own items of progress, grouped; a domain's progress is its
// objects'. Every object and relation of the blueprint must have an entry here, or the page refuses to load.

export const asOf = '2026-12-19'
export const basis = 'backend 工作区（提交 4428098 之后，已删除部署、测试运行的文件改动对比和数仓，未提交）'

export const statuses = {
  done: { label: '已实现', color: '#7bd88f', weight: 1 },
  partial: { label: '部分实现', color: '#ffdc72', weight: 0.5 },
  todo: { label: '未开始', color: '#8d8a7f', weight: 0 },
}

const worker = [
  ['执行能力', [
    ['运行会调用工具的 CLI agent', 'partial', 'harness 能运行 claude-code、codex、pi，它们会执行命令、读写文件（backend/components/harness）；还没有作为 Worker 运行组组装。'],
    ['使用任务包提供的查询接口', 'todo', '任务包还不存在。'],
    ['在任务包配给的弹性计算上执行查询，只带回结果', 'todo', ''],
  ]],
  ['产出与汇报', [
    ['按 Node Contract 产出：候选节点、证据引用、初始分类提案、不确定性', 'todo', ''],
    ['做完单独向 Task Agents 汇报工作总结（查询、覆盖范围、缺口、结果摘要）', 'todo', ''],
    ['被退回时补做这一份', 'todo', ''],
    ['验收通过后写入自己的产出位置', 'todo', ''],
  ]],
]

const work = [
  ['产出位置', [
    ['每个 Worker 一个自己的产出位置', 'todo', ''],
    ['只有验收通过的工作才写入', 'todo', ''],
  ]],
  ['内容', [
    ['wiki 节点：Fact、Entity、局部 Claim，附查询语句和原始记录编号', 'todo', ''],
    ['字段可被语义层引用为 evidence', 'todo', ''],
  ]],
]

// Each object: [section, [[item, status, note]]].
const objectProgress = {
  52: [
    ['任务定义', [
      ['接收任务输入', 'partial', '测试运行接受一个 workspace 目录和一段输入文本（backend/host/testrun.go），但不是外部测试任务。'],
      ['任务类型（必填）', 'todo', ''],
    ]],
    ['任务包带来的执行环境', [
      ['数据源目录与字段字典', 'todo', ''],
      ['查询接口', 'todo', ''],
      ['弹性计算配额', 'todo', ''],
      ['访问权限（只读，按任务授权）', 'todo', ''],
      ['任务参数（如重要性水平）', 'todo', ''],
    ]],
  ],
  58: [
    ['入口', [
      ['接收各类型的外部测试任务', 'todo', ''],
      ['登记任务', 'todo', ''],
    ]],
    ['追踪', [
      ['建立追踪看板', 'todo', ''],
      ['转交给 Task Agents', 'todo', ''],
    ]],
  ],
  22: [
    ['组装的生命周期', [
      ['草稿的新建、修改、删除', 'done', 'backend/host/store.go、server.go'],
      ['就绪检查', 'done', '实例、凭证、模型、选项、prompt 片段、权限路径、协作类型（backend/host/spec.go）'],
      ['发布定版，连同 prompt 片段内容', 'done', 'backend/host/store.go、assemble.go'],
      ['凭证只在服务器上配置，按名字引用', 'done', 'backend/host/credentials.go'],
      ['组装编辑界面', 'partial', 'frontend 有组装编辑和测试运行页面，但仍在调用已删除的部署、改动对比和数仓接口。'],
    ]],
    ['「组装 Agents」', [
      ['把 harness、prompt、协作和 workspace 组装成一组 agent', 'done', 'backend/factory'],
      ['组装 Task Agents 空间', 'todo', ''],
      ['组装 Semantic Agents 空间', 'todo', ''],
      ['组装 Worker 运行组空间', 'todo', ''],
    ]],
    ['Task Agents 必填参数', requiredParams.find(({ agent }) => agent === 'Task Agents').params.map(([name]) => [name, 'todo', ''])],
    ['Semantic Agents 必填参数', requiredParams.find(({ agent }) => agent === 'Semantic Agents').params.map(([name]) => [name, 'todo', ''])],
  ],
  24: [
    ['运行', [
      ['统一接口，只通过执行环境启动进程、读写文件', 'done', 'backend/components/harness/harness.go'],
      ['claude-code、codex、pi 三个适配器', 'done', 'backend/components/harness/claudecode、codex、pi'],
      ['实例注册表', 'done', 'backend/components/harness/registry.go'],
      ['取消时结束整个进程树', 'done', ''],
      ['上报进度事件：文字、工具调用和结果', 'partial', 'pi、claude-code 上报文字和工具；codex 只上报文字。'],
    ]],
    ['记忆管理', [
      ['一次运行内的会话保留、续接', 'done', 'Keep、Continue（backend/components/harness）'],
      ['每个 Agent 自己的记忆，跨运行保留', 'todo', ''],
      ['记忆继承（带入上一次运行的记忆）', 'todo', ''],
      ['人的纠正写进 Agent 记忆', 'todo', ''],
      ['加载 Skills', 'todo', ''],
    ]],
  ],
  25: [
    ['片段', [
      ['片段存储与增删改', 'done', 'backend/host/fragments.go'],
      ['按序拼接成 system prompt', 'done', 'backend/components/prompt'],
      ['绑定到实例', 'done', 'backend/factory'],
      ['发布时冻结片段内容', 'done', 'backend/host/assemble.go'],
    ]],
    ['按任务加载', [
      ['按任务类型成套加载提示词', 'todo', ''],
      ['Semantic Agents 四种组织任务的契约提示词', 'todo', ''],
      ['上次运行的经验随组装带入提示词', 'todo', ''],
    ]],
  ],
  26: [
    ['协作风格', [
      ['消息：派活、追问、转交、回复', 'done', 'backend/components/collaboration/messaging.go'],
      ['接力：只转交', 'done', 'messaging.go'],
      ['群聊：主持人轮流点名', 'done', 'groupchat.go'],
      ['总线：话题发布、订阅、按波次投递', 'done', 'bus.go'],
    ]],
    ['协作类型与规则', [
      ['solo、supervisor、hierarchy、swarm、group_chat、bus、custom 七种类型及就绪检查', 'done', 'backend/host/collaboration.go'],
      ['协作说明追加到每轮 system prompt', 'done', 'guide.go'],
      ['A2A 消息事件', 'done', 'collaboration.go'],
      ['轮次上限、中断与重跑', 'done', 'collaboration.go'],
    ]],
  ],
  27: [
    ['执行环境', [
      ['每次运行一个执行环境，只暴露授权挂载', 'done', 'backend/components/workspace/workspace.go'],
      ['私有临时空间，可保留为 Home', 'done', ''],
      ['本地实现', 'done', 'backend/components/workspace/local'],
      ['隔离、强制执行挂载', 'todo', '本地实现直接以当前用户运行。'],
    ]],
    ['任务的环境', [
      ['接入任务包带来的数据源与查询接口', 'todo', ''],
      ['任务包的只读访问权限落到挂载上', 'todo', ''],
      ['每个 Worker 的产出位置', 'todo', ''],
    ]],
  ],
  7: [
    ['执行', [
      ['执行一组 agent 的协作，逐轮调度', 'done', 'backend/runner'],
      ['并发上限', 'done', 'runner.Options.Concurrency'],
      ['workspace 写权限互斥', 'done', 'backend/runner/locks.go'],
      ['取消与超时', 'done', ''],
      ['测试运行：在 workspace 副本里跑，保留全过程', 'done', 'backend/host/testrun.go'],
    ]],
    ['承载三种空间', [
      ['Task Agents、Semantic Agents、多个 Worker 运行组同时运行', 'todo', '一次只跑一个组装。'],
      ['空间之间派发与汇报', 'todo', ''],
    ]],
    ['与人类监控', [
      ['上报运行观测', 'partial', '只覆盖单个组装的测试运行。'],
      ['接收纠正动作', 'todo', ''],
    ]],
  ],
  48: [
    ['问数', [
      ['从 Knowledge Runtime 读取知识问数', 'todo', ''],
      ['连续问数，受问数上限约束', 'todo', ''],
      ['每个 harness 有自己的记忆', 'todo', ''],
    ]],
    ['派发', [
      ['判断是否派发、派几个，不超过空闲 Worker 数', 'todo', ''],
      ['隔离派发，一个 Worker 一题，并发执行', 'todo', ''],
      ['等首次构建完成再进入第 2 轮', 'todo', ''],
    ]],
    ['验收与追踪', [
      ['逐份验收工作总结', 'todo', ''],
      ['不够只退回那一份补做', 'todo', ''],
      ['任务追踪，自己结束任务', 'todo', ''],
    ]],
  ],
  39: [
    ['触发', [
      ['首次构建：第 1 轮全部验收写入后，主线等待', 'todo', ''],
      ['定时旁路整理', 'todo', ''],
      ['新增节点达量触发', 'todo', ''],
      ['单次整理上限', 'todo', ''],
    ]],
    ['组织任务', [
      ['分类 Classification', 'todo', ''],
      ['归并 Consolidation', 'todo', ''],
      ['关联 Relationship', 'todo', ''],
      ['抽象 Abstraction', 'todo', ''],
      ['任务类型由派发的任务契约决定', 'todo', ''],
    ]],
    ['Ontology', [
      ['首次依据首轮产出起草并直接生效', 'todo', ''],
      ['之后随 Skills 带入', 'todo', ''],
    ]],
  ],
  44: worker,
  19: worker,
  17: worker,
  9: [
    ['两层', [
      ['语义知识层', 'todo', ''],
      ['知识产出层', 'todo', ''],
    ]],
    ['对外', [
      ['供 Task Agents 读取问数', 'todo', ''],
      ['回流给 Semantic Agents', 'todo', ''],
      ['上报知识观测、接收纠正', 'todo', ''],
    ]],
  ],
  42: [
    ['六类核心对象', [
      ['Semantic Domain', 'todo', ''],
      ['Ontology', 'todo', ''],
      ['Semantic Index（子 Index 与 Node 引用、语义范围、统计、版本）', 'todo', ''],
      ['Node', 'todo', ''],
      ['Relation', 'todo', ''],
      ['Evidence（来源、位置、原文引用或哈希、来源版本）', 'todo', ''],
    ]],
    ['追溯', [
      ['每条语义追溯到知识产出层的具体字段', 'todo', ''],
    ]],
  ],
  45: work,
  29: work,
  28: work,
  36: [
    ['观测', [
      ['运行事件记录（events.jsonl）', 'done', 'backend/host/runs.go'],
      ['实时推送（SSE），任何时候订阅都能回放全过程', 'done', 'backend/host/runs.go'],
      ['事件内容：轮次状态、模型文字、工具调用与结果、A2A 消息', 'done', ''],
      ['查看界面', 'partial', 'frontend 能看测试运行的事件流。'],
      ['覆盖 Task Agents、Semantic Agents、Worker 同时运行', 'todo', ''],
    ]],
    ['纠正', [
      ['发回纠正动作', 'todo', '目前只能取消。'],
      ['纠正写进 Agent 记忆', 'todo', ''],
    ]],
  ],
  32: [
    ['语义层面板', [
      ['展示概念、节点、关系', 'todo', ''],
      ['每条语义显示对应的产出层字段（evidence）', 'todo', ''],
    ]],
    ['纠正', [
      ['驳回错误归并、补充规则', 'todo', ''],
      ['只管语义，不管任务', 'todo', ''],
    ]],
  ],
  57: [
    ['探针', [
      ['记录人在 Agent 行为追踪上的观察与纠正', 'todo', ''],
      ['记录人在 Knowledge Control Plane 上的观察与纠正', 'todo', ''],
      ['不干扰被记录的观测和纠正', 'todo', ''],
    ]],
    ['交付', [
      ['交给 Producer', 'todo', ''],
    ]],
  ],
  49: [
    ['输入', [
      ['接收 Agent 运行记录', 'todo', '运行记录已保留在测试运行目录里，还没有交付。'],
      ['接收人类行为记录', 'todo', ''],
    ]],
    ['封装', [
      ['封装成 Skills', 'todo', ''],
      ['提交给人决定', 'todo', ''],
    ]],
  ],
  53: [
    ['决定', [
      ['人决定是否产出', 'todo', ''],
      ['按外部测试任务类型产出可移植包', 'todo', ''],
    ]],
  ],
}

// Relations: [status, what exists, what is missing].
const relationProgress = {
  2: ['partial', '测试运行的事件流就是运行观测（backend/host/runs.go）。', '观测还只覆盖单个组装的一次测试运行。'],
  4: ['todo', '只有取消。', '纠正动作发回 Agent Runtime、写进 Agent 记忆。'],
  6: ['todo', '运行记录已保留在测试运行目录里。', '交给 Producer。'],
  8: ['todo', '', '人类行为记录交给 Producer。'],
  '10-11': ['partial', '通用组装能组出一组 agent。', '按 Worker 运行组的职责组装。'],
  '10-12': ['partial', '通用组装能组出一组 agent。', '按 Worker 运行组的职责组装。'],
  '10-13': ['partial', '通用组装能组出一组 agent。', '按 Semantic Agents 的必填参数组装。'],
  '10-14': ['partial', '通用组装能组出一组 agent。', '按 Task Agents 的必填参数组装。'],
  16: ['todo', '', 'Worker 验收通过后写入自己的产出位置。'],
  18: ['todo', '', 'Worker 验收通过后写入自己的产出位置。'],
  46: ['todo', '', 'Worker 验收通过后写入自己的产出位置。'],
  30: ['todo', '', '语义知识上报给知识控制平面。'],
  33: ['todo', '', '知识控制平面发回纠正。'],
  43: ['todo', '', 'Semantic Agents 写入组织结果，更新 Index。'],
  47: ['todo', '', '从 Task Agents 空间派发到 Worker 运行组空间：一个 Worker 一题，不超过空闲 Worker 数。'],
  72: ['todo', '', 'Worker 运行组向 Task Agents 空间汇报工作总结，逐份验收、退回补做。'],
  50: ['todo', '', 'Task Board 转交给 Task Agents。'],
  51: ['todo', '', '外部测试任务进入 Task Board。'],
  54: ['todo', '', 'Semantic Agents 读取 Ontology、Index、Taxonomy。'],
  55: ['todo', '', 'Task Agents 从 Knowledge Runtime 读取知识问数。'],
  56: ['todo', '', 'Producer 提交 Skills，人决定是否产出可移植包。'],
  59: ['todo', '', '探针记录行为追踪上的人工观察与纠正。'],
  61: ['todo', '', '探针记录知识控制平面上的人工观察与纠正。'],
  68: ['todo', '', '首轮完成后触发首次构建，之后定时或达量触发旁路整理。'],
  70: ['todo', '', '按 Index 状态创建递归组织任务，满足终止条件就停。'],
}

// Progress of a list of statuses: the share done, partial counting half, and how many of each.
export function tally(list) {
  const counts = Object.fromEntries(Object.keys(statuses).map((s) => [s, 0]))
  let score = 0
  for (const s of list) {
    counts[s]++
    score += statuses[s].weight
  }
  return { counts, total: list.length, percent: list.length ? Math.round((score / list.length) * 100) : 0 }
}

export const objects = Object.fromEntries(Object.entries(objectProgress).map(([id, sections]) => {
  const items = sections.flatMap(([, list]) => list.map(([, status]) => status))
  return [id, { sections, ...tally(items) }]
}))

export const relations = Object.fromEntries(Object.entries(relationProgress).map(([id, [status, done, gap]]) => [id, { status, done, gap }]))

// A domain or group's objects, those of the domains it contains included.
const scopeList = [...regions, ...groups]
export function objectsIn(id) {
  const scope = scopeList.find((s) => s.id === id)
  if (!scope) return []
  return [...scope.nodes, ...(scope.contains ?? []).flatMap(objectsIn)]
}

// A domain's progress: the items of all its objects.
export function scopeProgress(ids) {
  return tally(ids.flatMap((id) => objects[id].sections.flatMap(([, list]) => list.map(([, status]) => status))))
}

// The progress must cover the blueprint exactly: catch a missing or stale entry when the module loads.
function coverExactly(what, expected, given) {
  const missing = expected.filter((id) => !given.includes(id))
  const stale = given.filter((id) => !expected.includes(id))
  if (missing.length || stale.length) {
    throw new Error(`${what}: no progress for [${missing}]; progress for [${stale}], which the blueprint lacks.`)
  }
}
coverExactly('Objects', Object.keys(modules), Object.keys(objectProgress))
coverExactly('Relations', connections.map(({ id }) => id), Object.keys(relationProgress))
for (const [id, { sections }] of Object.entries(objects)) {
  for (const [section, list] of sections) {
    for (const [item, status] of list) {
      if (!statuses[status]) throw new Error(`Object ${id}, ${section}, ${item}: unknown status "${status}".`)
    }
  }
}
for (const { status } of Object.values(relations)) {
  if (!statuses[status]) throw new Error(`Unknown relation status "${status}".`)
}
