import { connections, groups, modules, regions, requiredParams } from './map'

// How far the code is along this blueprint, shown at /project (see Progress.jsx). It only reads the
// architecture in map.js. Every object has its own items of progress, grouped; a domain's progress is its
// objects'. Every object and relation of the blueprint must have an entry here, or the page refuses to load.

export const asOf = '2026-12-22'
export const basis = 'main（05911a7：#8、#3、#18、#11、#5、#14、#4、#7、#6、#13、#15、#19、#9 已合并），加上 issue-10 分支上的旁路整理'

export const statuses = {
  done: { label: '已实现', color: '#7bd88f', weight: 1 },
  partial: { label: '部分实现', color: '#ffdc72', weight: 0.5 },
  todo: { label: '未开始', color: '#8d8a7f', weight: 0 },
}

const worker = [
  ['执行能力', [
    ['运行会调用工具的 CLI agent', 'done', '#38，backend/agents/workers：空间由组件管理组装（factory.Assembly），每做一题跑一次协作（runner.Collaborate）；harness 能运行 claude-code、codex、pi'],
    ['使用任务包提供的查询接口', 'done', '#38，任务包的查询接口（MCP）作为工具放在组装里交给运行组；带工具目前只有 claude-code 支持'],
    ['在任务包配给的弹性计算上执行查询，只带回结果', 'done', '#38，查询在任务包的查询接口里、按任务包的计算配额执行（#37），运行组只带回结果'],
  ]],
  ['产出与汇报', [
    ['按 Node Contract 产出：候选节点、证据引用、初始分类提案、不确定性', 'done', '#38，交回 <report> JSON，严格解码，按 Node Contract 校验（production.Check）；字段只能依据授权的数据源、字段字典和文档，来源类型和版本由代码按任务包填；不合格带着原因重来，最多 3 次'],
    ['做完单独向 Task Agents 汇报工作总结（查询、覆盖范围、缺口、结果摘要）', 'done', '#38，每题一份 taskagents.Report：工作总结和候选节点，逐份交给 Task Agents 验收'],
    ['被退回时补做这一份', 'done', '#38，退回的题回到原来的运行组，带上原因和上一次交回的结果；运行组正忙就等它'],
    ['验收通过后写入自己的产出位置', 'done', '#38，做这道题的运行组以自己的身份写入 Knowledge Runtime 的知识产出层，写不进别的运行组的 Work'],
  ]],
]

const work = [
  ['产出位置', [
    ['每个 Worker 一个自己的产出位置', 'done', 'Worker 只能写自己的 Work（#3，backend/knowledge/production）'],
    ['只有验收通过的工作才写入', 'done', '写入要带 Task Agents 的验收；写入后不可改，数据库也拒绝改写（#3）'],
  ]],
  ['内容', [
    ['wiki 节点：Fact、Entity、局部 Claim，附查询语句和原始记录编号', 'done', '候选节点带类别、陈述、所依据的字段（数据源、字段、位置——查询条件写在这里、来源版本）、初始分类提案和不确定性（#3）；Worker 运行组按 Node Contract 产出（#38）'],
    ['字段可被语义层引用为 evidence', 'done', '证据必须是候选节点所依据的字段（#3）'],
  ]],
]

// Each object: [section, [[item, status, note]]].
const objectProgress = {
  52: [
    ['任务定义', [
      ['接收任务输入', 'partial', '任务包是一个 Harbor 任务：题面是 instruction.md，答案交付到 task.toml 唯一的 artifact（#42，backend/entry/taskpack）；经 Task Board 接收任务见对象 58'],
      ['任务类型（必填）', 'done', 'task.toml 的 [metadata.fuwalls] 没有任务类型就拒绝加载（#37、#42）'],
      ['题目与标准答案', 'done', '题目是 instruction.md；标准答案和评分规则只在 tests/（verifier）和 solution/ 里，从不交给答题的 agent，environment/ 里有和它们内容相同的文件就拒绝；没有 tests/ 的是盲测任务。DABstep 的 10 道开发题各是一个 Harbor 任务，verifier 用官方判分规则，Harbor 实跑 oracle 全得 1 分、nop 全得 0 分（#42）。判分归 Evaluation'],
    ]],
    ['任务包带来的执行环境', [
      ['数据源目录与字段字典', 'done', '每个数据源一张表，字段字典是一份文档；数据、字典、文档都要在 [metadata.fuwalls] 的 files 里，打开前逐个校验 SHA-256（#37、#42）'],
      ['查询接口', 'done', 'MCP 的 list_sources、query、read_document，由 host taskpack-tools 在 agent 的 stdio 上提供（#37）'],
      ['弹性计算配额', 'partial', '配额由 [metadata.fuwalls] 的 compute 给出：每条查询的时限、带回行数，一个任务的查询次数，查询在数据所在处执行（#37）；按需扩缩计算还没有'],
      ['访问权限（只读，按任务授权）', 'done', '任务只读被授权的数据源，由 SQLite 的 authorizer 在引擎层逐条语句把关（#37）'],
      ['任务参数（如重要性水平）', 'done', '[metadata.fuwalls] 的 parameters，经 list_sources 告诉任务（#37、#42）'],
    ]],
  ],
  58: [
    ['入口', [
      ['接收各类型的外部测试任务', 'done', 'backend/entry/taskboard 接收一个 Harbor 任务或一个 dataset（目录或 zip），host 提供上传接口 /api/taskboard，前端 /taskboard 上传 zip，被拒时写明原因（#42）'],
      ['登记任务', 'done', '逐题下载列出的文件、校验，整份通过才登记，否则逐题说明原因、不留东西；记下名字、登记人、时间，每题的任务类型、难度、有没有 verifier（#42）'],
    ]],
    ['追踪', [
      ['建立追踪看板', 'done', '每道题的状态（已登记、已转交、进行中、已回答、已判分或无判分、失败）连同分数和失败原因，重启后中断的题记为失败，host 接口可读，前端 /taskboard 按提交列出、题没结束时自动刷新（#42）；运行过程归人类监控域（#50）'],
      ['转交给 Task Agents', 'done', '一题一次 Evaluation，同一份提交按顺序做，后一题继承前一题的记忆，授权全部数据源；Evaluation（backend/evaluation）回答后用任务自带的 verifier 经 Harbor 在 Docker 里判分（#42）。host 用启动时指定的三份已发布组装组装 Evaluation，同一份提交的题共用一个知识库（#53 PR 3b）'],
    ]],
  ],
  22: [
    ['组装的生命周期', [
      ['草稿的新建、修改、删除', 'done', 'backend/host/store.go、server.go'],
      ['就绪检查', 'done', '实例、凭证、模型、选项、prompt 片段、权限路径、协作类型（backend/host/spec.go）'],
      ['发布定版，连同 prompt 片段内容', 'done', 'backend/host/store.go、assemble.go'],
      ['凭证只在服务器上配置，按名字引用', 'done', 'backend/host/credentials.go'],
      ['组装编辑界面', 'partial', 'frontend 有组装编辑和测试运行页面，能编辑 Knowledge Runner、Knowledge Runtime 两种由运行空间提供的实例（#60）；测试运行的结果页显示状态、用时、回答或错误、对话和运行过程，可切换和删除历史记录（#66）；但仍留有部署页面的入口和数仓字段，它们的接口已经删除。'],
    ]],
    ['「组装 Agents」', [
      ['把 harness、prompt、协作和 workspace 组装成一组 agent', 'done', 'backend/components/factory'],
      ['给实例配任务带来的工具，每一轮交给 harness', 'done', 'Assembly.Tools（backend/components/factory）'],
      ['组装 Task Agents 空间', 'done', 'host 把指定的已发布组装用作 Evaluation 的 Task Agents：入口是协作的入口，问数实例按命名约定（asker、asker-*）找出，问数工具按每次提问挂上（#53 PR 3b）'],
      ['组装 Semantic Agents 空间', 'done', '组装里能写 Knowledge Runner、Knowledge Runtime 两种由运行空间提供的实例（knowledge-runner、knowledge-runtime）；按约定读出空间在 semanticagents（#53 PR 3a）；host 把指定的已发布组装用作 Evaluation 的语义空间，成员挂上语义层和任务包工具（#53 PR 3b）'],
      ['组装 Worker 运行组空间', 'done', 'host 把指定的已发布组装用作 Evaluation 的 Worker 运行组：入口是协作的入口，每个实例挂上这道题的任务包工具，同时干活的组数由启动参数定（#53 PR 3b）'],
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
      ['上报一次运行用掉的 token', 'partial', 'claude-code 上报（harness.EventUsage）；codex、pi 还没有。'],
      ['接上任务带来的工具（stdio 上的 MCP 服务，如任务包的查询接口）', 'partial', 'claude-code 支持（Request.Tools，--mcp-config --strict-mcp-config）；codex、pi 带工具的请求返回 ErrToolsUnsupported。'],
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
      ['绑定到实例', 'done', 'backend/components/factory'],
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
      ['执行一组 agent 的协作，逐轮调度', 'done', 'backend/agents/runner'],
      ['并发上限', 'done', 'runner.Options.Concurrency'],
      ['workspace 写权限互斥', 'done', 'backend/agents/runner/locks.go'],
      ['取消与超时', 'done', ''],
      ['测试运行：在 workspace 副本里跑，保留全过程', 'done', 'backend/host/testrun.go'],
    ]],
    ['承载三种空间', [
      ['Task Agents、Semantic Agents、多个 Worker 运行组同时运行', 'done', '一次 Evaluation 里三个空间一起运行：Task Agents 派给多个 Worker 运行组，Knowledge Runner 在语义空间上构建（#53 PR 3b）'],
      ['空间之间派发与汇报', 'todo', ''],
    ]],
    ['与人类监控', [
      ['上报运行观测', 'partial', '只覆盖单个组装的测试运行。'],
      ['接收纠正动作', 'todo', ''],
    ]],
  ],
  48: [
    ['问数', [
      ['从 Knowledge Runtime 读取知识问数', 'done', '#39，Task Agents 自己的只读知识工具（taskagents.Knowledge，host knowledge-tools），每次决定固定在一个语义版本上读，回答记下所读的版本'],
      ['连续问数，受问数上限约束', 'done', '#39，一次决定的问数跨工具服务计数，用完拒绝并提示据已问到的决定'],
      ['每个 harness 有自己的记忆', 'partial', '#39，之前各轮的决定和任务追踪由代码写进每轮的局面，上一次运行的记忆可继承（Evaluation.Memory）；harness 跨轮次延续对话还没有'],
    ]],
    ['派发', [
      ['判断是否派发、派几个，不超过空闲 Worker 数', 'done', '#39，派发数超过空闲数、用了未授权的数据源都被拒绝并说明原因，空间重新决定；只用现有知识能回答的直接回答'],
      ['隔离派发，一个 Worker 一题，并发执行', 'done', '#39，经 taskagents.Workers 接口；Worker 运行组（#38）实现它之前，功能测试用 testbed 的临时 Worker'],
      ['等首次构建完成再进入第 2 轮', 'done', '#39，第 1 轮派发时、任何 Work 写入之前就把全部题登记给 Gate（Dispatched），放弃的题告诉它（Dropped）；题都结束后 Advance，放行才进入第 2 轮，失败最多重试 3 次（#9）'],
    ]],
    ['验收与追踪', [
      ['逐份验收工作总结', 'done', '#39，每份单独验收，通过才由 Worker 写入（带 Task Agents 的验收）；不符合 Node Contract 的直接退回'],
      ['不够只退回那一份补做', 'done', '#39，只退回那一份、退给原来的 Worker，带上原因，每题最多退回 2 次'],
      ['Semantic Agents 交回补做任务的出口', 'done', '#39，经 Knowledge Runtime 的未解决事项：开着的证据不足、互相矛盾事项按这次决定的语义版本写进局面，派发可以针对它们（covers），追踪记录记下；事项由 Semantic Agents 组织补查的 Work 之后了结。直接加没有 Work 的节点被拒时，拒绝原因指明这条路'],
      ['任务追踪，自己结束任务', 'partial', '#39，结构化的追踪记录（主体、范围、口径、要查什么、状态、退回原因、结论），由 Task Agents 通过或放弃来结束任务；记录在结果里交给调用方，还没有存进 Knowledge Runtime'],
    ]],
  ],
  39: [
    ['触发', [
      ['首次构建：第 1 轮全部验收写入后，主线等待', 'done', '#9，Knowledge Runner 的 Gate'],
      ['定时旁路整理', 'done', '#10，Knowledge Runner 的 Bypass'],
      ['新增节点达量触发', 'done', '#10；知识变更（待复核）达量同样触发，没有新增节点也不遗漏'],
      ['单次整理上限', 'done', '#10，每次运行领取一批，上限只限领取不限读取'],
    ]],
    ['组织任务', [
      ['分类 Classification', 'todo', ''],
      ['归并 Consolidation', 'todo', ''],
      ['关联 Relationship', 'todo', ''],
      ['抽象 Abstraction', 'todo', ''],
      ['任务类型由派发的任务契约决定', 'done', '任务契约（knowledge/runner Contract：提示词来自 Prompt 管理、结果可提交的操作）由 Knowledge Runner 声明，Space 不给没有契约的任务（#6）；同一种语义 Agent 按事件写明的契约做分类、归并、关联、抽象、复核，结果按契约校验；正式的契约表是 semanticagents.TaskContracts（#53），契约提示词的底稿在 blueprint/sediment/prompts/semantic'],
      ['为 Knowledge Runner 运行语义空间：总线入口不调用模型，总线安静时问 Runner 下一步', 'done', 'backend/agents/semanticagents（#8）'],
      ['按约定从组装读出语义空间；每层对象按 Runtime 写给成员；成员读语义层的工具', 'done', 'semanticagents.Conventional、ServeLayer（host semantic-tools）（#53 PR 3a）'],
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
      ['语义知识层', 'partial', '六类对象的存储、读取与追溯（#3，backend/knowledge/runtime）；唯一写入口是变更请求，校验后原子生效，连同实际 Diff 和版本记入 Semantic Change Log（#18）；每个已提交的版本都能按原样一致读取（#11）；证据与证据关联、写入依据、来源变化后的重新验证（#5）；Index 组织状态、本体起草在 #4、#7'],
      ['知识产出层', 'done', 'Worker 写入验收过的 Work（#3）'],
    ]],
    ['对外', [
      ['供 Task Agents 读取问数', 'todo', ''],
      ['回流给 Semantic Agents', 'partial', '被拒的变更请求经语义空间里 Knowledge Runtime 的入口实例，连同原因回到提交者（#53 PR 2）；每层的结果交给 Knowledge Runner（#53 PR 1）'],
      ['上报知识观测、接收纠正', 'partial', '接收纠正的契约已有（#13，Runtime.Correct、Runtime.Corrections、Runtime.CorrectionContracts）；客观事实按版本窗口从变更日志计数：请求、实际变更、人工纠正三类分开（#19，Runtime.Facts）；KCP 的观测和纠正入口已有（#12）；质量指标在 #17'],
    ]],
  ],
  42: [
    ['六类核心对象', [
      ['Semantic Domain', 'done', '#3，backend/knowledge/semantic'],
      ['Ontology', 'done', '不预置，Semantic Agents 起草后经校验直接生效（#3、#7）；本体版本由变更日志算出，每版记下改了什么、为什么；概念有稳定 ID、名称、别名、定义、适用范围、属性、关系约束、来源和版本，可修订、复用（记为别名）、废弃；修订和废弃按 #14 列出待复核的知识；本体包作为独立契约带入后续运行，只供起草'],
      ['Semantic Index（子 Index 与 Node 引用、语义范围、统计、版本）', 'done', '树形单父、Node 多引用、语义范围与覆盖概念、挪动与调整（#3、#4）；未解决事项是结构化对象，记种类、对象、状态和依据；统计与最后变化的版本读时计算，按稳定 ID 去重（Runtime.IndexState）；按范围和概念检索'],
      ['Node', 'done', '未分类、已分类、归并进统一节点、失效；稳定身份，追溯到多个候选节点（#3）'],
      ['Relation', 'done', '类型须是 Ontology 定义过的，可跨语义域（#3）'],
      ['Evidence（来源、位置、原文引用或哈希、来源版本）', 'done', '只记客观来源，类型、版本、位置取自 Work 的字段（#3、#5）；来源类型可扩展，非数据库来源必须写明位置；有效性与旧版本可读性随来源变化，复核由 Semantic Agents 做（#5）'],
      ['证据关联：支持或反驳及程度，同一证据可支持 A、反驳 B', 'done', '#5，EvidenceLink'],
      ['节点验证状态与证据分开：有证据的说法仍是未验证', 'done', '#5，VerifyNode'],
    ]],
    ['追溯', [
      ['每条语义追溯到知识产出层的具体字段', 'done', 'Runtime.Trace：节点及归并进来的节点 → Worker、Work、候选节点、字段与证据；综合结论 → 所依据的节点（#3）；关系 → 证据与两端（#5，TraceRelation）'],
      ['按证据反查它支撑或反驳的语义', 'done', '#5，LinksFrom'],
      ['影响识别：从变化沿依赖找出直接与间接受影响的对象和路径；关系类型标明传播才传播，循环即止', 'done', '#14，Runtime.Impact'],
      ['来源变更定位到记录、字段或位置；受影响对象列为待复核而非判定失效，复核结论进变更日志', 'done', '#14，UpdateSource、Recheck、ResolveRecheck'],
      ['写入要有依据：综合结论和关系所依据的节点能追到 Work，悬空引用与循环依赖被拒', 'done', '#5'],
    ]],
    ['写入约束', [
      ['没有通用增删改查：每类对象有自己的操作和允许的发起者', 'done', '#3；调用方传参声明身份'],
      ['一批操作全部生效或一条都不写；对象只失效不删除，仍被引用时拒绝失效', 'done', '#3；数据库的外键与触发器是第二道防线'],
      ['语义状态只经变更请求改变：校验后原子提交，同时生成实际 Diff 和新版本；没有变化的不产生版本', 'done', '#18，Runtime.Submit'],
    ]],
    ['版本', [
      ['每个已提交的版本都能按原样一致读取，不复制知识库；同一版本上多次读取结果相同', 'done', '#11，Runtime.At，由变更日志还原'],
      ['每个语义版本绑定本体版本；来源版本记在证据上', 'done', '#11、#3'],
      ['纠正产生新版本，历史版本不变', 'done', '#18、#11'],
    ]],
    ['人工纠正与规则', [
      ['统一的纠正契约：四类组织结果、Ontology、证据、验证状态和规则，按类型校验操作，只有人能纠正', 'done', '#13，Runtime.Correct'],
      ['纠正同步生效：权限、引用完整性、基础版本冲突校验后原子提交，受影响的对象列为待复核，不等修复', 'done', '#13，复核沿用 #14'],
      ['正式纠正记录：操作者、类型、对象、基础与结果版本、理由、依据、变更前后、状态（生效、冲突、被拒、已撤销等）', 'done', '#13，Runtime.Corrections，由变更日志得出'],
      ['规则与结果纠正分开：规则写明适用范围，只有人能设立、修订、撤销，保留版本历史；按范围读取适用规则', 'done', '#13，semantic.Rule、Runtime.Rules'],
      ['确定性规则在提交时校验：规则要求分开的节点不会被归并为一', 'done', '#13，同一请求里新建再归并的也拦下'],
      ['长期保留与压缩、历史版本浏览', 'todo', '#11 的 P1'],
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
      ['查看界面', 'done', '#50 PR B：独立 Evaluation 观察页、Task Board 跳转、实时与历史记录；真模型 Edge 浏览器验收在产品源码 aa84f44 上通过，352 条事件的序号、种类和身份一致；其后的产品改动只经脚本化回归和对这次运行记录的回放验证，没有再跑真模型。'],
      ['覆盖 Task Agents、Semantic Agents、Worker 同时运行', 'done', '#50 PR B：DABstep 第 5 题经真实 Task Board、三个空间同时在页面可见，22 条后断线续接、完整回放 352 条，Harbor 判 1 分（真模型，产品源码 aa84f44）。'],
      ['统一事件契约：Evaluation、空间、协作、轮次、Agent 实例、序号、种类、时间、内容；来源说不出的字段留空，不猜', 'done', '#50 PR A，backend/oversight/agenttrace；协作 ID 由 runner 给，空间和 Evaluation 由 host 给，序号由日志写入层按写入顺序给'],
      ['Task Agents 的业务事实（决定、首次构建、派发、汇报、退回再做、验收、放弃、失败）单独上报，不混进协作的 A2A 消息，每条带出自哪次协作', 'done', '#50 PR A，taskagents.Evaluation.Facts；Worker 的协作由 workers 在 Report.Collaboration 里给出；真模型跑通：backend/host/.runs/TestE2ETaskBoardEvaluates/20261227-165808（派发、汇报、退回、再汇报、验收、首次构建、第 2 轮回答，每条都带出自哪次协作）'],
      ['断线按序号续接不重不漏，结束后从文件完整回放；记录被截断、损坏、缺失或没写全时如实标明不完整，不声称完整', 'done', '#50 PR A'],
      ['状态分层：Agent 轮次状态、Task Agents 的题处置、Evaluation 状态分开；Evaluation 状态以 Task Board 为准，回答结束不等于成功', 'done', '#50 PR A'],
    ]],
    ['纠正', [
      ['发回纠正动作', 'todo', '目前只能取消；纠正写进记忆归 Agent harness。'],
    ]],
  ],
  32: [
    ['语义层面板', [
      ['展示概念、节点、关系', 'done', '#12，backend/oversight/kcp 与 frontend/src/features/kcp：面板就是知识图谱（Cytoscape.js），按语义域、索引（含下级）、概念逐层筛选或从节点逐步展开，有节点上限；变更、纠正、运行、待处理都在图旁，选中即在图上标出'],
      ['每条语义显示对应的产出层字段（evidence）', 'done', '#12，证据链：语义结论 → Work 与候选节点 → 证据（支持或反驳及程度、有效性、来源可读性）→ 字段、位置与来源版本；综合结论逐层展开所依据的节点'],
      ['Semantic Diff 作为观测入口', 'done', '#12，按 Semantic Run、结果、版本区间、对象、种类、变化类型看提案与实际 Diff；无变化和被拒的提案也在内'],
      ['当前与历史版本', 'done', '#12，任何已提交的版本都能按原样读，历史只读；Index 组织状态在所读版本上按 Runtime.IndexState 的口径计数'],
      ['按 Evaluation 定位并实时观测它的语义层', 'partial', '#64 第一阶段：host 的 /api/evaluations/{id}/kcp 只凭 Task Board 登记的 Evaluation ID 找到它那份提交的知识库，只读打开，没有就说明在等待，不拿别的库顶替；前端 /evaluations/:id/kcp 复用面板，区分本题回答所读版本与提交当前版本，历史版本旁不显示后来的变化；运行观察页与它互有入口。用合成数据验收过。还差：真模型的浏览器验收、把变化归到具体某道题'],
    ]],
    ['纠正', [
      ['驳回错误归并、补充规则', 'done', '#12 的纠正入口经 Runtime.Correct 提交（#13）：类型、可用操作和可作废的对象来自纠正契约，基于打开时的当前版本，冲突按记录拒绝；可撤销已生效的纠正'],
      ['只管语义，不管任务', 'done', '面板只读语义层与 Semantic Run 记录，不派发、不推进、不结束任何任务（#12）'],
      ['为人服务的助理', 'partial', '#12：factory 之外由 host 运行的 Claude Code，只有面板的工具（oversight/kcp/tools，MCP），人基于图谱提问，助理拟纠正交人检查后提交；提示词 oversight/kcp/tools/assistant.md 真模型（deepseek-v4.1-flash）跑通'],
    ]],
  ],
  57: [
    ['探针', [
      ['两个控制平面统一的事件契约：观察、调查、结果纠正、补充规则、撤销；对象带版本，上下文和正式结果只引用 ID，理由没说就记未知', 'done', '#15，backend/oversight/trace'],
      ['记录人在 Agent 行为追踪上的观察与纠正', 'partial', '事件入口已有（#15，backend/host 的 /api/trace/events）；前端还没有发送事件'],
      ['记录人在 Knowledge Control Plane 上的观察与纠正', 'done', '#12：看对象记观察，展开证据链记调查，纠正、设规则、撤销各记一次并指向纠正记录；没说名字之前不记，记录失败不打扰人'],
      ['不干扰被记录的观测和纠正：异步记录、幂等去重，丢失计数可观测，可用纠正记录对账', 'done', '#15，Recorder、Health、Unrecorded；纠正生效不依赖探针（#13）'],
    ]],
    ['交付', [
      ['交给 Producer', 'todo', '事件可按运行、类型、正式结果读取（#15）；Producer 在 #16'],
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

// Objects the issues propose and the architecture does not have yet. They are shown at /project only, in
// the domain the issues place them, and say so; map.js is not changed for them. None now: Knowledge
// Runner and Semantic Change Log, which #18 proposed, are in the architecture since its review.
export const extraObjects = {}

objectProgress[62] = [
  ['外层调度', [
    ['首次构建触发：首轮验收完成、Work 已持久化后触发', 'done', '#9，Gate：只等首轮实际派发的任务，按 Evaluation 持久化状态，重复通知只构建一次，按最低可用语义状态放行，失败写明原因可重试'],
    ['旁路整理：定时或达量触发，合并重复触发', 'done', '#10，Bypass：定时、新增节点和变更达量触发，同时满足或运行中再触发只跑一次；待组织集合由 Runtime 从语义层判断，一次只有一个旁路运行持有，成功结束才标为已处理，失败的批次回到等待；随 Evaluation 收尾'],
    ['人工纠正：语义 Agent 运行中随最新版本嵌入；非运行时作为触发事件', 'partial', '运行中的纠正随最新版本被读到（#8、#13）；非运行时作为触发事件在 #10'],
  ]],
  ['内层递归', [
    ['按层运行：层内由 Semantic Agents 接力，总线安静时由 Runner 决定下一层', 'done', '#8，backend/knowledge/runner（Run、Runner），语义空间一侧 backend/agents/semanticagents'],
    ['下一层只组织上一层要求的：变更影响、Index 状态信号、Agent 提议，去掉组织过的', 'done', '#8；影响和信号由 Knowledge Runtime 判断（#53：runtime.Runtime 的 Version、Outcome，从变更日志和同一版本的语义层推出）；Agent 提议随变更请求经正式入口进来，下一层的 Outcome 带上（#53 PR 2：Submission.Proposals，原因 proposal:<请求 ID>）'],
    ['运行中的人工纠正随最新版本被读到，影响到的对象进入下一层', 'done', '#8'],
    ['三类退出：正常完成、等待、强制退出（无进展、层数、轮数、时间、取消、失败、遗留），留下原因、未解决项和没做完的范围', 'done', '#8'],
    ['每层记录 Runner 的判断：是否继续、新旧变更、去重', 'done', '#8'],
    ['同一 Run ID 幂等；从已结束的运行接着做', 'done', '#8，Start、Resume'],
    ['资源记录与 Token 预算：每层记下已用的轮数和 token，超过预算即强制退出', 'done', '#8；token 由 harness 上报，目前只有 claude-code 上报'],
  ]],
  ['组织任务', [
    ['四类组织任务的派发与生命周期', 'done', '#6：任务契约、按契约派发与结果校验；归并可撤销（UnmergeNode）'],
    ['纠正后调度修复任务、创建重新验证任务', 'partial', '来源变化和人工纠正影响到的对象由 Runtime 列为待复核（#14、#13），Runner 作为 verify 任务交给语义空间；非运行时由纠正触发整理在 #10'],
  ]],
  ['运行事实', [
    ['稳定的 Run ID 与运行状态', 'done', '#8 的运行记录（RunRecord）由 Knowledge Runtime 保存，代次由数据库原子分配，按状态可列出（#19，Runtime.Begin、SaveRun、LoadRun、Runs）'],
    ['记录每次运行绑定的语义版本', 'done', '#8 的运行记录里每层和退出都记着语义版本；#11 之后可按这些版本读回当时的语义层'],
    ['运行事实接口：待处理增量、处理结果、失败与 no-op', 'done', '运行记录里有每层交给语义空间的对象、Runner 的判断、退出原因与遗留范围；请求的生效、无变化、被拒、失败按 Run 从变更日志计数（#19，Runtime.Facts）'],
  ]],
]
objectProgress[63] = [
  ['记录', [
    ['记录 Semantic Agent 提交的变更请求：操作、理由、依据、Run、基础版本，以及结果（生效、无变化、被拒、失败）', 'done', '#18，backend/knowledge/runtime（Submit、Request）'],
    ['记录原子提交前后比对出的实际 Diff，与语义层改动、新版本在同一事务里', 'done', '#18（Change：Before、After、变化类型）；数据库保证 Diff 只挂在生效请求的版本上，日志不能删改'],
    ['幂等键、基础版本冲突、失败后用同一个键重试', 'done', '#18'],
    ['记录人工纠正', 'done', '纠正走同一机制，变更请求带上纠正类型和对象，产生新版本、不覆盖历史（#18）；正式纠正记录由日志得出（#13，Runtime.Corrections）'],
  ]],
  ['被消费', [
    ['作为下一轮递归组织的增量上下文', 'partial', '可按版本、Run、对象读取实际 Diff（#18）；Knowledge Runtime 的 Outcome 用它给 Knowledge Runner 提供每层的变更和影响（#53）；Semantic Agents 正式消费还没有'],
    ['供 KCP 按运行、对象、变更类型观测', 'done', 'KCP 图谱旁的变更面板：按 Semantic Run、结果看提案，选中即在图上标出改过的对象（#12）'],
  ]],
]

// The open feature issues, and the part each plays for the objects it concerns.
export const issueBase = 'https://github.com/musclebigger/chimera-ant/issues/'
const KR = 62
const SCL = 63
// The same part for each of the three Work outputs.
const toWorks = (role) => ({ 45: role, 29: role, 28: role })
export const issues = [
  [3, '六类语义对象模型与存储', 'P0 · MVP', { 42: '六类对象的模型与存储', ...toWorks('知识产出层的持久化'), 9: '数据底座' }],
  [4, 'Index 组织状态管理', 'P0 · MVP', { 42: 'Index 只存组织状态', 39: '决定组织结构与状态更新', [KR]: '消费 Index 状态用于调度' }],
  [5, 'Evidence 字段级追溯存储', 'P0 · MVP', { 42: 'Evidence 与追溯存储', ...toWorks('被追溯的产出字段') }],
  [6, '四类语义组织任务执行', 'P0 · MVP', { 39: '分类、归并、关联、抽象的语义判断', [KR]: '组织任务的契约与生命周期' }],
  [7, 'Ontology 起草与版本化生效', 'P0 · MVP', { 39: 'Ontology 起草与演化判断', 42: 'Ontology 版本与原子发布' }],
  [8, '递归组织与终止判定', 'P0 · MVP（高级策略 P1）', { [KR]: '内层递归控制与确定性退出', 39: '判断语义上是否继续' }],
  [9, '首次语义层构建触发', 'P0 · MVP', { [KR]: '首次构建触发与幂等', 48: '确认首轮验收，等待构建完成', 9: '确认 Work 已持久化' }],
  [10, '旁路语义整理调度', 'P0 · MVP', { [KR]: '旁路调度、批次领取、触发合并' }],
  [11, '语义层版本快照', 'P0 · MVP（历史浏览 P1）', { 9: '原子发布与一致性读取', 42: 'Semantic Version', 48: '问数时选用版本', [KR]: '记录运行绑定的版本' }],
  [12, 'KCP 语义面板', 'P0 · MVP', { 32: '语义面板：概念、节点、关系与证据' }],
  [13, '人工纠正交互与提交 API', 'P0 · MVP', { 32: '纠正交互与提交入口', 42: '校验与原子生效、正式纠正记录', [KR]: '调度纠正后的修复任务' }],
  [14, '语义与字段双向追溯', 'P0 · MVP（多层分析 P1）', { 42: '依赖查询与影响识别', [KR]: '创建重新验证任务', 32: '影响清单展示与下钻' }],
  [15, '人类行为探针记录', 'P0 · MVP（完整轨迹 P1）', { 57: '探针记录观察与纠正' }],
  [16, '干预转 Skills 封装', 'P1 · 迭代二（占位）', { 49: '把干预记录封装成 Skills', 53: '人工决定与可移植包' }],
  [17, '语义质量看板', 'P0 · 迭代二', { 32: '语义质量指标的定义、计算与展示' }],
  [18, 'Semantic Diff 语义变更记录', 'P0 · MVP（待架构评审）', { [SCL]: '变更请求、实际 Diff 与纠正记录', 42: '原子提交并生成 Diff', 39: '提交变更请求', 32: '观测差异、发起纠正', [KR]: '运行协调，提供 Run ID' }],
  [19, '语义质量指标数据接口', 'P0 · MVP', { [KR]: '运行事实接口', 9: '知识事实接口' }],
  [37, '外部测试任务包', 'P0 · MVP', { 52: '任务包的格式、加载与按任务授权的查询接口' }],
  [38, 'Worker 运行组', 'P0 · MVP', { 44: '用任务包的查询接口产出 Work', 17: '用任务包的查询接口产出 Work', 19: '用任务包的查询接口产出 Work', ...toWorks('验收通过后写入自己的产出位置') }],
  [39, 'Task Agents', 'P0 · MVP', { 48: '问数、派发、验收与任务追踪', 9: '供问数读取的语义层（带版本）' }],
  [42, 'Task Board 任务入口与追踪看板', 'P0 · MVP', { 58: '接收、登记、追踪任务并转交 Task Agents' }],
].map(([number, title, priority, roles]) => ({ number, title, priority, roles, state: 'open' }))

// The issues of an object, with the part each plays for it.
export const issuesOf = (id) => issues.filter(({ roles }) => id in roles).map((issue) => ({ ...issue, role: issue.roles[id] }))

// What the temporary agent spaces of backend/testbed teach, kept here after they are removed: for each
// component they stand in for, the space that stands in, the lessons for its real development, and the
// prompts written for it, each with whether a run on a real model bore it out. The test bed is not
// committed; the prompts are copied to blueprint/sediment/prompts, which is.
export const sedimentBase = 'https://github.com/musclebigger/chimera-ant/blob/main/blueprint/sediment/'
const workerRun = '2026-12-20 真模型运行，backend/testbed/.runs/TestE2EWorkerSpace/20261220-123604'
const taskAgentsRun1 = '2026-12-24 #39 功能测试第 1 次：真的 Task Agents（agents/taskagents，群聊）从 DABstep 第 5 题出发，经临时 Worker、真的 Knowledge Runner 首次构建，backend/testbed/.runs/TestE2ETaskAgents/20261224-143012'
const taskAgentsRun2 = '2026-12-24 #39 功能测试第 2 次，backend/testbed/.runs/TestE2ETaskAgents/20261224-143424'
const taskAgentsRun3 = '2026-12-24 #39 功能测试第 3 次（回答必须先问语义层之后），backend/testbed/.runs/TestE2ETaskAgents/20261224-143827'
const handBackRun = '2026-12-24 #39 补做出口的功能测试（语义层预先放一个只统计 2023 年 1 月的节点和一个证据不足事项），backend/testbed/.runs/TestE2ETaskAgentsHandBack/20261224-171125'
const workersRun = '2026-12-24 #38 功能测试：真的 Task Agents 派给真的 Worker 运行组（agents/workers），backend/testbed/.runs/TestE2ETaskAgents/20261224-231843 与 TestE2ETaskAgentsHandBack/20261224-232310'
const workersRunAfter = '2026-12-24 #38 改提示词后重跑，backend/testbed/.runs/TestE2ETaskAgents/20261224-233040'
const reviewerRun = '2026-12-25 #42 PR B 功能测试：Task Agents 群聊加上 reviewer，backend/testbed/.runs/TestE2ETaskAgents/20261225-194134'
const reviewerRunAfter = '2026-12-25 #42 PR B 改 reviewer 提示词后重跑，backend/testbed/.runs/TestE2ETaskAgents/20261225-194952'
const hostRun = '2026-12-27 #53 PR 3b 功能测试：host 用三份经接口发布的组装（提示词取 blueprint/sediment/prompts）组装 Evaluation，DABstep 第 5 题经 Task Board 转交、作答、harbor 判分，backend/host/.runs/TestE2ETaskBoardEvaluates/20261227-091429'
const hostRunRelative = '2026-12-27 #58 评审第 1 轮修复后重跑（服务以相对路径的数据目录启动），backend/host/.runs/TestE2ETaskBoardEvaluates/20261227-094016'
const workerSpace = {
  space: '真的 Worker 运行组（agents/workers）运行 testbed 组装的空间：一个带任务包查询工具的 agent（worker/node.md），一个运行组一次一题。最早的临时空间是主控（worker-lead 带 worker-1、worker-2，worker/lead.md、worker/worker.md），#38 完成后从 testbed 删除',
  prompts: [['worker/lead.md', 'verified'], ['worker/worker.md', 'verified'], ['worker/node.md', 'revised']],
  lessons: [
    ['候选节点的证据字段只能写数据源的字段，Worker 仍会把文档写进去：第 5 题的 Worker 把 context/manual.md 和 context/payments-readme.md 当作 Type: document 写进候选的 Fields，Task Agents 的 reviewer 在验收时指出，退回只改这一处，第二次交对。验收挡住了，但 worker/node.md 应当直接写明：文档里的定义写进陈述，Fields 只写数据源的字段。', hostRun],
    ['交回格式由接收方校验，模型漏写时带着原因重来：两次运行里，Worker 第一次回复都只写了叙述，没有 <report> 块；运行组按「回复里没有 <report> 块」让它重来，第二次就交对了，不合格的结果没有到验收。只在提示词里要求格式不够；把「没有 <report> 块的回复不算交回，会被要求重来」写进 worker/node.md 后重跑，第一次就交对了。', workersRun + '；' + workersRunAfter],
    ['模型出格式错误的方式不固定，靠接收方校验加上具体原因才兜得住：评审修复后的一次运行，Worker 第一次交回的 JSON 少了结尾的括号，第二次多写了一个 answer 字段，都按具体原因（unexpected EOF；unknown field "answer"）重来，第三次交对。严格解码不能放松：放过不认识的字段，拼错的字段名（如 feilds）会被悄悄吞掉。3 次的上限够用，但每次重来都是一轮完整的协作，格式出错的代价不小。', '2026-12-24 #38 评审修复后重跑，backend/testbed/.runs/TestE2ETaskAgents/20261224-234831'],
    ['字段的来源类型和版本由代码按任务包填，不由模型写：两次运行写入的 Work 里，数据源字段都是 database、文档（payments-readme）字段是 document，版本都是任务包里文件的 SHA-256；临时 Worker 原来一律记成 database，文档字段的类型是错的。', workersRun],
    ['主控拆分有效：主 agent 按主体切分（S11 给 worker-1，S12 给 worker-2），互不重叠，每份都带上它需要的数据，Worker 只做自己那份。', workerRun],
    ['结构不合格的产出由代码挡回，并说清原因：#39 的临时 Worker（一个带任务包查询工具的 agent，worker/node.md）第一次交回的结果里没有候选节点，Task Agents 按 Node Contract 校验后不经验收直接退回，并附上原因；第二次交回的三个候选节点都带上了字段和定位，验收通过后写入。', taskAgentsRun3],
    ['产出必须是机器可读、可校验的结构：主 agent 和两个 Worker 都按 Node Contract 写出了候选节点和证据引用，但都是 4KB 上下的 Markdown 叙述。Knowledge Runtime 要接收并校验产出，只靠提示词约束格式不够。', workerRun],
  ],
}
const semanticRun2 = '2026-12-20 真模型运行（入口换成 Knowledge Runner 的替身后），backend/testbed/.runs/TestE2ESemanticSpace/20261220-124639'
const semanticRun = '2026-12-20 真模型运行（事件驱动版），backend/testbed/.runs/TestE2ESemanticSpace/20261220-124149'
const taskRun = '2026-12-20 真模型运行，backend/testbed/.runs/TestE2ETaskSpace/20261220-123410'
const toolRuns = '2026-12-20 真模型运行，带 DABstep 查询工具的单个 Claude Code agent，backend/testbed/.runs/TestE2ETaskEnvTool/'
const krRun = '2026-12-20 #8 功能测试：真的 Knowledge Runner 在真模型的语义空间上，backend/testbed/.runs/TestE2EKnowledgeRunner/20261220-195838'
const krRun2 = '2026-12-20 #8 功能测试（加上 Token 预算后重跑）：backend/testbed/.runs/TestE2EKnowledgeRunner/20261220-200954'
const krTokensRun = '2026-12-20 #8 功能测试：10 万 token 预算，backend/testbed/.runs/TestE2EKnowledgeRunnerOutOfTokens/20261220-201518'
const krResumeRun = '2026-12-20 #8 功能测试：被打断后接着做，backend/testbed/.runs/TestE2EKnowledgeRunnerResume/20261220-201948'
const rtRun = '2026-12-20 #3 功能测试：语义空间的变更经真的 Knowledge Runtime 落库，backend/testbed/.runs/TestE2EKnowledgeRunner/20261220-221407'
const rtRun2 = '2026-12-20 #3 功能测试（PR #24 复审修正后重跑）：backend/testbed/.runs/TestE2EKnowledgeRunner/20261220-225510'
const rtResumeRun = '2026-12-20 #3 功能测试（PR #24 复审修正后，被打断后接着做）：backend/testbed/.runs/TestE2EKnowledgeRunnerResume/20261220-230304'
const sclRun = '2026-12-20 #18 功能测试：变更经 Runtime.Submit 记入 Semantic Change Log，backend/testbed/.runs/TestE2EKnowledgeRunner/20261220-233109'
const sclRun2 = '2026-12-21 #18 功能测试（PR 复审修正后重跑）：backend/testbed/.runs/TestE2EKnowledgeRunner/20261221-000924'
const sclResumeRun = '2026-12-21 #18 功能测试（PR 复审修正后，被打断后接着做）：backend/testbed/.runs/TestE2EKnowledgeRunnerResume/20261221-001831'
const verRun = '2026-12-21 #11 功能测试：成员提交时写上读到的版本，backend/testbed/.runs/TestE2EKnowledgeRunner/20261221-005503 与 TestE2EKnowledgeRunnerResume/20261221-010033'
const evRun = '2026-12-21 #5 功能测试：成员记证据、标支持或反驳、验证节点，backend/testbed/.runs/TestE2EKnowledgeRunner/20261221-135411 与 TestE2EKnowledgeRunnerResume/20261221-140310'
const impRun = '2026-12-21 #14 功能测试：一轮组织后改掉成员证据所在的数据源，再跑一轮复核，backend/testbed/.runs/TestE2EKnowledgeRunnerSourceChange/20261221-183424'
const ruleRun = '2026-12-22 #13 功能测试：运行前人设下规则「N-05 与 N-06 不得归并」，backend/testbed/.runs/TestE2EKnowledgeRunnerKeepsToPeoplesRules/20261222-013715'
const harborRun = '2026-12-25 #42 用 Harbor 0.25 实跑 DABstep dataset：oracle agent 与 nop agent 各跑 10 题'
const harborTaskAgentsRun = '2026-12-25 #42 题面改为 Harbor 任务的 instruction.md 后重跑 Task Agents，backend/testbed/.runs/TestE2ETaskAgents/20261225-020359'
const krOutcomeRun = '2026-12-25 #53 PR 1 功能测试：Knowledge Runner 在真模型的语义空间上，每层的结果改由正式的 runtime.Runtime.Outcome 给出，backend/testbed/.runs/TestE2EKnowledgeRunner/20261225-170222'
const boardRun = '2026-12-25 #42 功能测试：DABstep 第 49、5 题作为一个 dataset 交给 Task Board，按顺序转交给 Evaluation（testbed 组装的 Task Agents 在真模型上作答），harbor 在 Docker 里用任务的 verifier 判分，backend/testbed/.runs/TestE2ETaskBoard/20261225-144137'
const pr50Run = '2026-12-27 #50 PR A 真模型功能测试：DABstep 第 5 题经 Task Board 转交、作答（NL，判 1 分），运行中订阅记录、第 20 条后断开再续接，backend/host/.runs/TestE2ETaskBoardEvaluates/20261227-161203'
const pr50Tests = '2026-12-27 #50 PR A 经 host API 的脚本化回归（backend/host/evaluations_test.go）'
const pr50BTests = '2026-12-27 #50 PR B 脚本化浏览器与 host 回归（backend/host/observation_browser_test.go、observation_regression_test.go）'
const pr50BOutage = '#50 PR B 评审后的脚本化回归：frontend/src/features/evaluations/watch.test.ts（假时钟）、backend/host/observation_browser_test.go 的 TestE2EObservationBrowserOutage（真实浏览器断网超过 30 秒）和 TestE2EObservationBrowserHostRestart（代理后面的 host 断开、重启），都不调用模型'
const pr50BRun = '2026-12-27 #50 PR B 真模型 Edge 浏览器功能测试：backend/host/.runs/TestE2ETaskBoardEvaluatesBrowser/20261227-203336（352 条，DABstep 第 5 题判 1 分，产品源码 aa84f44）'
const issue64Run = '2027-01-02 #64 第一阶段用合成数据的脚本化回归（backend/host/evaluation_kcp_test.go、frontend/src/features/kcp/source.test.ts、backend/host/observation_browser_test.go 的 TestE2EObservationBrowserSemanticLayer）与浏览器验收，没有调用模型'
const boardSurvey = '2026-12-25 #42 PR B 开工前的调查'
const taskpackRun = '2026-12-23 #37 功能测试：真模型（Claude Code 接 deepseek-v4.1-flash）只用任务包的工具答 DABstep 的简单开发题，backend/entry/taskpack 的 TestE2EAnAgentAnswersWithThePackage'
const entryRun = '2026-12-26 #53 PR 2 功能测试：Semantic Agents 按 Runtime 的操作编码交变更请求，经语义空间里 Knowledge Runtime 的入口实例提交，backend/testbed/.runs/TestE2EKnowledgeRunner/20261226-003721'
const entryStallRun = '2026-12-26 #53 PR 2 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunner/20261226-004952'
const entryEvidenceRun = '2026-12-26 #53 PR 2 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunnerSourceChange/20261226-015848，补上记证据的要求后重跑 backend/testbed/.runs/TestE2EKnowledgeRunner/20261226-023246'
const entryLoopRun = '2026-12-26 #53 PR 2 第 3 轮评审后的功能测试，backend/testbed/.runs/TestE2EKnowledgeRunner/20261226-034149'
const entryDownRun = '2026-12-26 #53 PR 2 第 5 轮评审后的功能测试，backend/testbed/.runs/TestE2EKnowledgeRunner/20261226-041252'
const krRoundsRun = '2026-12-20 #8 功能测试：3 轮预算，backend/testbed/.runs/TestE2EKnowledgeRunnerOutOfRounds/20261220-195706'
export const sediment = {
  39: {
    space: 'testbed 组装的语义空间，由正式的 agents/semanticagents 运行：事件驱动的总线（Knowledge Runner 的入口把每层的对象按任务发布到话题；成员是同一种语义 Agent，提示词是协议加全部任务契约，按事件写明的契约做分类、归并、关联、抽象、复核并按订阅的事件接力；变更请求用 Runtime 的操作编码发布到 changes，Knowledge Runtime 的入口实例按契约检查后提交，被拒的经 receipts.<成员> 回给提交者。两个入口都不调用模型）。成员经 semview 直接读 Knowledge Runtime 的数据库',
    prompts: [['semantic/protocol.md', 'revised'], ['semantic/tasks/classify.md', 'revised'], ['semantic/tasks/consolidate.md', 'revised'],
      ['semantic/tasks/relate.md', 'revised'], ['semantic/tasks/abstract.md', 'revised'], ['semantic/tasks/verify.md', 'revised']],
    lessons: [
      ['总线上的发布写在回复里，模型会当成工具来调：正式组装第一次跑，复核成员把 <publish topic="changes"> 当成一个叫 publish 的工具调用，报「没有这个工具」之后才改写成回复里的标签，请求随后生效。semantic/protocol.md 应当直接说明：发布是回复里的 <publish> 标签，不是工具。', hostRun],
      ['拒绝要回到提交者，而总线上发布者听不到订阅者的回复：Knowledge Runtime 在空间里的入口实例把被拒的请求和原因发布到提交者自己订阅的回执话题（receipts.<成员>），把它唤醒去改；全部生效时不回，不多占轮次。正式格式第一次真跑时入口回执 26 次，成员据此改好重交。', entryRun],
      ['一次发布里 JSON 写坏了，整批请求都不生效，后面引用它们的请求也跟着失败：分类成员建语义域的那批因为 JSON 写坏全被拒，之后把候选做成节点的请求都因为「没有这个语义域」被拒。提示词要事先说清这个后果，让成员发布前核对。', entryRun],
      ['只带提议、没有操作的请求原先被拒成「需要幂等键和操作」，成员看不懂：提议跟着引出它的变更走，没做成节点的候选下一层本来就会再交，所以不支持只提议，但拒绝原因要直接说清。回执也不能把请求的整段理由抄回去（模型的理由动辄几百字），只引开头认出是哪个请求即可。', entryRun],
      ['去掉一步到位的便利操作后，成员就不做那件事了：旧词汇里有一个 evidence 操作替成员记证据并关联，换成 Runtime 的 record evidence 加 link evidence 两步之后，三层里一条证据都没记，来源变化时也就找不出要复核的对象。提示词改为做成节点时在同一个请求里记下并关联证据后，主测试记了 18 条，来源变化影响到的 19 个对象全部复核完。', entryEvidenceRun],
      ['给成员看的标识不要自己拼接再让它拆：证据字段显示成「数据源.字段」，可数据源名本身带点（payments-readme.md、acquirer_countries.csv），成员从第一个点拆开，记证据被拒。改为原样给出 {Source, Name}。', entryEvidenceRun],
      ['成员每一轮都失败时，运行照样以 Completed 结束：模型服务不认模型名（unrecognized_model），两层里分类、归并成员的四轮全部失败，总线因此安静下来，Knowledge Runner 当作这一层做完了，0 个变更、0 个请求，结束状态却是 completed。成员的失败要算进 Runner 的判断（比如一层里成员全都失败就按失败退出），不能和「没有可做的」混为一谈。', entryDownRun],
      ['一轮里同一个工具、同样的参数可以无限重复：抽象成员一轮里以完全相同的参数调了 175 次 semantic_rules，每次都是「没有适用的人工规则」，这一轮就用了 2758 万 token，靠运行的 token 预算才停下。它还按提示词里「发布前核对一遍」去用 PowerShell 校验 JSON，提示词已改为自己检查、不借工具。harness 要能发现一轮里的重复调用并结束这一轮（和空闲超时一起另起任务）。', entryLoopRun],
      ['一轮里模型不再输出时没有任何超时：抽象成员拿到三次查询结果后，模型 53 分钟没有再回任何东西，直到整次运行的时间预算用完被取消，这一层什么都没留下。harness 需要空闲超时，把停住的一轮按可重试的失败结束（另起任务）。', entryStallRun],
      ['引用对象要写 ID，被拒后要有人重提：#39 的首次构建里，classifier 定义概念时把关系类型写成名字 supports（ID 是 RT-supports），被拒后整个 Semantic Run 再没有人提出概念，结束时没有生效的概念和索引，首次构建失败；Task Agents 重试后的新一次运行才建成。拒绝结果要回到提交者，并说清该怎么改。', taskAgentsRun1],
      ['语义 Agent 空间用总线时必须事件驱动：发布者不决定谁来处理，成员的产出本身就是触发下一步的事件，入口只注入事件、在没有新事件时收尾。让入口按任务判断发到哪个话题、收集结果再汇总，就退化成了主控。', '2026-12-20 评审 testbed 语义空间的第一版设计'],
      ['由一个 agent 决定派给谁，容易过度派发：第一版里任务只要求分类和归并，入口却把分类、归并、关联、抽象四个话题全发了，四个成员都跑了一遍。', '2026-12-20 真模型运行（第一版），backend/testbed/.runs/TestE2ESemanticSpace/20261220-123212'],
      ['总线的入口在中途被事件唤醒时，任何回复都会直接回答用户、结束整次协作，其他成员还在跑的轮次会被取消。所以入口不能订阅变更请求、边收边等；变更请求应由成员直接提交给 Knowledge Runtime（#18），testbed 用一个只记录、不调用模型的替身接收。', '2026-12-20 读 collaboration 总线实现（components/collaboration/bus.go）'],
      ['事件驱动跑通且质量更好：分类、归并、关联、抽象按事件接力，成员互相引用彼此的结论（关联引用归并的 F-02，抽象把别名猜测标为被 F-02 阻断，并指出关联结果的证据缺失），「相似不代表相同」也守住了（名字相近的 N-07 被拒绝合并）。', semanticRun],
      ['变更请求需要稳定的编号：成员自发给结论编了 F-01、CR-04、dedup_key 之类的编号，用来互相引用和去重（归并第二次被唤醒时据此判断没有新发现，不再重复提交）。真系统应由 Knowledge Runtime 给变更请求分配编号，而不是各自发明。', semanticRun],
      ['订阅和路由由总线完成，不是 agent 的事：事件发给谁、一波结束后投递、没有新事件时收尾，全是按规则执行，不需要判断。只有分类、归并、关联、抽象这些语义判断才由 agent 做；把新节点放上总线是 Knowledge Runner 的职责（关系 68），由代码做。事件驱动版的入口一开始也写成了调用模型的 agent，后来改成不调用模型的替身。', '2026-12-20 评审 testbed 语义空间的事件驱动版'],
      ['事件驱动让成员互审：归并第二次被分类结果唤醒时，没有重复提交已有结论，而是审查分类新提出的概念，并否决了两个：「疑似关联方」是两个实体间的关系状态，不是一类实体；「期末集中确认收入」是异常线索，不是与「主营业务收入」同层的业务概念。Ontology 的新概念经这样的交叉审查，比单个成员说了算可靠。', semanticRun2],
      ['成员提案冲突时，谁来裁决还没有着落：分类提议新概念，归并否决，归并把决定「留给 Knowledge Runtime」。但 Knowledge Runtime 不做语义判断（#18），事件驱动的空间里又没有主控。冲突的提案怎么收敛，要在 Ontology 起草与生效（#7）和变更记录（#18）里定下来。', semanticRun2],
      ['变更请求需要统一的格式：成员都自发用 JSON 提交，但字段各不相同。要有一份所有成员共用的变更请求格式（#18 的 Semantic Change Request），Knowledge Runtime 才能统一校验。', semanticRun],
      ['共用一份变更请求格式后，成员提交的 45 条变更只有 1 条被拒（重复提交已有的关系），格式问题消失。格式和工作约定写在所有成员共用的 protocol 提示词里，各成员的提示词只写职责。', krRun],
      ['语义空间要能读语义层的最新版本、能回到原始数据核对证据：成员经 semview 读语义层 34 次、经 taskenv 查数据 100 次。归并 Crossfit_Hanna 的依据是两个独立数据源用同一商户键关联，并核对了 MCC；名字相近的 Golfclub_Baron_Friso 没有被误并。', krRun],
      ['语义空间把单个 agent 靠不住的术语问题沉淀成了带出处的结论：DABstep 的「欺诈」按金额比率算，单个 agent 两次只答对一次；语义空间里，按笔数算的说法（N-03）被标为和手册定义相矛盾，并形成综合结论 S-FraudManualDefinition 说明两种口径。后续任务直接引用它即可。', krRun],
      ['本体真由成员自己定义时，它们会建出自己的语义域和关系类型，不一定是示例里那几种：13 个候选节点，成员定义了 4 个语义域、4 种关系类型（defined_by、depends_on、governed_by、qualifies）和 10 个概念；按笔数算欺诈的说法没有建成"矛盾"，而是建成受手册定义约束、被另一说法限定，再用综合结论说明两种口径。测试和指标不能按业务关系的名字下判断，要看语义是否成立。', rtRun],
      ['语义 Agent 自己查数据发现了新事实，却没有让它成为事实的路：分类成员核对时发现两家商户的收单国在 merchants 与 payments 里互相矛盾，直接提交新建事实节点 N-14～N-16，Runtime 按规则拒绝（事实只来自验收过的 Work），它原样重提了三次，后续关联又引用这些不存在的节点被拒 6 次。语义空间要有把新发现交回 Task Agents 补做任务的出口，拒绝结果也要说出该走哪条路，而不只说不行。', rtResumeRun],
      ['关系类型有编号也有名字，成员会拿名字当编号用：接着做的那次，关联成员用 depends_on、describes、supports 等名字提交关系，而定义好的类型编号是 RT-depends_on 等，15 条被拒里有 12 条是这个原因。拒绝时只说「没有这个关系类型」，成员看不出是写错了编号。协议要说清引用用编号，拒绝原因要列出名字相同的已定义类型。', sclResumeRun],
      ['把证据和验证分开后，成员能区分「有证据」和「成立」：两次运行成员共记了 8 条证据，用一条按金额算欺诈率的证据反驳了按笔数算的 N-03，把 N-03 标为被反驳、N-04 标为成立；有证据支持的说法仍要成员自己判断后才标为成立。', evRun],
      ['成员会把一个候选节点的几条证据行拼成一条提交：证据要原样抄录其中一条，拒绝原因列出可选的证据行之后，才看得出该抄哪一条。给 agent 的选择最好可枚举，拒绝时列出可选项。', evRun],
      ['复核交给成员后，成员会回到数据重新计算，而不是因为来源变了就作废：一次来源变化列出 9 个待复核对象，归并成员逐一复算并写明理由（如笔数 NL 2955 > BE 2493 仍成立），9 个都记为仍成立——测试里来源只换了版本号、数据没变，这个判断是对的。受影响不等于错误，这一点提示词里讲清楚就能做到。', impRun],
      ['人工规则按范围交给成员，成员会读、会守，也会转告：运行前设下「N-05 是商户档案、N-06 是交易统计，统计不并进商户实体，用关系连到它」（只限归并任务），四种任务的成员各按自己的任务读了 15 次 semantic_rules，归并成员没有提交归并，把规则转告给关联成员，关联成员新定义关系类型 RT-stat-about，建了 N-06 → N-05。65 个请求全部生效，没有一次撞规则。范围限定的是谁要遵守，不妨碍成员在协作里互相转告。', ruleRun],
      ['成员不一定记证据：最近三次 2～3 层的真实运行里，有两次成员一条证据都没记（概念、归类、索引都有），来源变化因此碰不到任何对象。协议里证据是可选操作；语义空间要靠证据追溯和来源变化的复核，正式的 Semantic Agents 应把「每个结论关联它依据的证据」写成任务契约的必做项，而不是可选。', '2026-12-22 #10 功能测试的前两次，backend/testbed/.runs/TestE2EKnowledgeRunnerOrganizesBesideTheMainLine/20261222-021807 与 20261222-114442'],
      ['成员如实记下做不了的事，而不是硬下结论：MCC 7993 实际是 Video Amusement Game Supplies（商号里的 Golfclub 不能作业务依据），两个数据源的收单国对不上，capture_delay 为 2 不在手册列出的取值里。这 3 条未解决事项让运行以「等待」结束，正是 #8 里暂停等待的正当来源。', krRun],
    ],
  },
  62: {
    space: '',
    prompts: [],
    lessons: [
      ['触发语义组织就是往总线上放事件：Knowledge Runner 不需要调用模型，也不进语义 Agent 空间做判断，它只把新的候选节点（或纠正、变更）作为事件放上总线，并在总线安静下来后得知这次组织结束。testbed 里它的替身就是一段不调用模型的代码。', '2026-12-20 评审 testbed 语义空间的事件驱动版'],
      ['一次语义组织的结果不在协作的回答里：事件驱动的语义空间中，入口看不到变更请求，它的最终回答只说明注入了什么。Knowledge Runner 判断一次运行的结果（有无变化、处理了什么），要读 Knowledge Runtime 收到的变更请求，而不是读协作的回答。', semanticRun],
      ['一次运行的轮数由事件决定，事先定不下来：同样 8 个候选节点，事件接力下归并被唤醒了两次，总共 4 分多钟。Knowledge Runner 的资源上限和超时要按事件接力的深度来设，而不是按成员个数。', semanticRun],
      ['抽象可以自己喂自己：修正后重跑的那次，第 2 到第 4 层每层都只生成新的综合结论，每个新结论又是一条新变更，「没有新变更」的退出条件挡不住，一直跑到 4 层的上限。变更影响（#14）和 Index 信号（#4）不应只因为新增了综合结论，就再要求抽象一遍。', sclRun2],
      ['按层递归在真 agent 上跑通：13 个候选节点，第 1 层生效 36 条变更；第 2 层只组织第 1 层要求的 11 项（归并影响到的两个节点、9 条跨概念关系）；第 3 层的 2 项没有再产生变更，以「等待」结束，剩下 3 条要外部确认的未解决事项。共 3 层、4 分钟，在预算之内。去重起了作用：第 3 层要求组织的 11 项里有 9 项组织过，被去掉。', krRun],
      ['「提议下一步」用不用因运行而异：第一次运行成员一条提议也没有，下一层全靠 Runtime 的影响和信号；重跑时三层分别提了 4、6、1 条，第 3 层的输入一部分来自提议。Runner 不能只靠提议决定继续与否，三个来源都要有。', krRun + '；' + krRun2],
      ['任务身份是（对象、任务），不能把来源算进去：两个成员各自提议关联 N-12、N-01、N-11，提议编号不同，第一版按（对象、任务、原因）去重，就派了两次。已改为同一任务只派一次、来源合并保留；组织过的任务只在输入变了（新的变更影响到它，或新的信号要求它）之后才再派，单凭新提议不再派。', krRun2 + '；2026-12-20 #8 评审'],
      ['对 Knowledge Runtime 的每次调用都要有时限，收尾也不例外：第一版收尾时去掉了取消信号，也就没有了截止时间，Runtime 一卡住，Run 就挂住。只加截止时间不够，Runtime 的实现可能不理 context，所以调用放进 goroutine，到时不再等；保存超时要报错，不能把内存里的状态当成已保存。', '2026-12-20 #8 评审'],
      ['不再等的写入照样可能落盘，所以运行记录要条件写入，先后不能看墙钟，也不能用"最新分配的代次"去挡：复审先复现了第一次保存超时、重试完成后，旧写入迟到把 Completed 改回 Running；第一次修复用开始时刻当代次，时钟一回拨照样被覆盖；第二次修复改由 Knowledge Runtime 原子分配代次，却又让 SaveRun 只接受最新分配的代次，结果放弃了的尝试迟到的 Begin 拿走了更大的代次，把正在跑的重试挡在外面。最终的规则：代次由持久层原子分配，SaveRun 只看（代次，修订号）是否比已保存的新。放弃 Begin 的尝试什么都不写，能迟到落盘的写入，代次一定小于之后的重试。', '2026-12-20 PR #23 第二、三、四次复审'],
      ['验收测试要从真正的入口走：首层去重第一次只做在了运行记录里，测试也只测了 Run 对象，实际交给语义空间的仍是原始列表；改为从 Runner.Start 断言语义空间实际收到什么。每个修复都要先确认测试在没修时会失败。', '2026-12-20 PR #23 第三次复审'],
      ['"要不要再派"和"记录哪些来源"要分开判断，第一层也要合并：复审发现第一层同一任务仍会派两次，而任务因新变更重派时，同一层的提议被当成"已组织过"丢掉了。', '2026-12-20 PR #23 复审'],
      ['用量要按协作计费的口径来数：语义空间第一版按「开始运行」事件数轮次，预算用完时，已经计入预算但还没来得及运行就被取消的轮次被漏数，单元测试偶发少算 1 轮。改为每个出现过的轮次都算，因为每个已启动的轮次至少会报告它怎么结束的。', '2026-12-20 #8 单元测试 TestOrganizeTellsWhenTheRoundsRunOut 的偶发失败'],
      ['被打断的层要把交给它的对象全部留下：3 轮的预算在第一波就用完，接收变更的那一轮被截掉，0 条生效。Runner 按退出规则留下了全部 13 个对象，供以后的运行接着做。如果只留下「它影响到的」，这 13 个节点就丢了。', krRoundsRun],
      ['留下的范围真的接得上：被 3 轮预算打断的运行留下 13 个节点，Resume 开的新运行从这 13 个开始，3 层、16 轮、87 万 token 后以「等待」结束，记录里连着前一次运行。接续不需要重新扫描语义层。', krResumeRun],
      ['资源大头在核对证据，不在语义判断：一次运行里成员调用 taskenv 120 次（查询 100 次）。#8 的预算除了轮次、时间和 token，计算预算还应当包括任务包的查询次数。', krRun],
      ['Agent 结束不等于语义层可用，Runner 的「完成」也不等于：首次构建的一次真实运行 57 秒、2 层就以完成结束，分类成员建了 3 个域、7 个概念并归类了全部 13 个节点，但没有人做抽象，语义层没有索引；Gate 按最低可用语义状态拒绝放行，写明「没有索引组织语义层」。缺的组织要由语义层的状态要出来：替身原来只对未分类节点和跨概念关系发信号，加上「没有索引组织的节点」之后，重跑时第 2 层就把它交给抽象，成员建了 4 个索引，3 层用完时语义层已可用，在 v64 放行。', '2026-12-22 #9 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunnerReleasesTheSecondRound/20261222-020226 与 20261222-020518'],
      ['没有新增节点时，知识变更照样要触发整理，而且只能触发一次：首轮之后人纠正了一个概念的定义，17 个归在它下面的对象列为待复核，新增节点为 0；Bypass 按变更达量启动一次旁路运行，成员逐个复核，17 个都记为仍成立，结算后不再等待，再次通知也没有重跑。待复核开着不等于还在等：被旁路运行领取过、之后没再变化的，就不再领取，否则没解决的复核会让旁路一轮接一轮地跑。', '2026-12-22 #10 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunnerOrganizesBesideTheMainLine/20261222-114730'],
      ['Token 预算要按百万级来设，并且要能在层中途停下：13 个候选节点的一次运行用了 214 万 token（4 层、28 轮），第 1 层就占 120 万，其中多数是缓存读取。10 万 token 的预算在第一波的 3 轮里就被超过（用了 22 万），语义空间立即取消协作，13 个对象全部留给以后。如果只在层与层之间检查，超出会大得多。', krRun2 + '；' + krTokensRun],
    ],
  },
  36: {
    space: 'Evaluation 的观测（#50 PR A）：host 把三个空间的协作事件和 Task Agents 的业务事实写进每次 Evaluation 的 events.jsonl，oversight/agenttrace 只读地组织，host 提供实时推送和回放',
    prompts: [],
    lessons: [
      ['看板把题记为「进行中」时，Answerer 可能还没建好这次 Evaluation 的记录（先建目录、打开知识库）。观察者这时订阅不能当成「没有记录」直接报错，要在看板说 Evaluation 没结束期间等记录出现；看板说已结束仍没有记录，才是这次回答没有留下记录。', pr50Tests],
      ['真模型跑下来，一道题会牵出好几次协作：Worker 每次交回（含退回再做）是一次新协作，Task Agents 每次复核又是一次。协作 ID 虽然按规律拼成（如 worker-2-<题>-r1-1），但观测不能靠拆字符串把它们和题对上；要由来源在业务事实里直接说出自哪次协作：Worker 运行组在汇报里给出，复核结论由 Task Agents 给出。另外首次构建在 Semantic Agents 里只是一次协作，却占了整份记录的一半以上（768 条里约 410 条），观察页要能在这一次协作里按轮次和成员展开。', pr50Run],
      ['Answerer 返回后 Harbor 还在判分，判分也可能失败：记录写完只说明回答过程结束了，Evaluation 的状态必须读看板。记录本身是否完整，要看它是否读到了回答结束的那条事件，而不是看文件是否存在：写盘失败后日志只留前缀，服务中断留下的记录没有结尾，旧记录没有结尾也不能当成完整。', pr50Tests],
      ['SSE 结束只说明答题记录结束。前端独立轮询 Task Board 的终态；脚本化浏览器人为卡住 verifier，分别释放成功和失败，已确认在两条路径中 UI 都先显示「已回答，判分中」与「记录完整」。EventSource 的 error 不提供 HTTP 状态，用概况区分记录缺损/未建立和连接中断，从最后连续的序号续接。', pr50BTests],
      ['断网和记录损坏要分开重试。原来两者共用 5 次上限，断网超过 15.5 秒，或没有新事件的安静期里断开几次，页面就永久停流。现在网络中断不限次数，从 0.5 秒退避到最多 8 秒；概况读取恢复时立即从最后连续的序号续接。序号缺口、条数不符、格式错误最多重试 5 次，之后明确报错；损坏的记录每次都能连上，所以计数只在收到新事件时清零，连接成功不算。EventSource 异常关闭时另用一次请求读出 HTTP 状态：400、404 停止，代理或服务暂时出错（5xx）继续重连。', pr50BOutage],
      ['不能只靠 EventSource 的 error 发现断线。浏览器和 host 之间有代理时（Vite），host 一侧断开，代理仍让浏览器的连接开着，页面没有任何错误，会一直显示「已连接」，缺的事件和结尾永远不来。要用独立轮询的概况来核对：概况从失败中恢复就续接；概况连续两次说还有事件或记录已写完，而流什么都没送来，也续接。安静的流还要先发一行 SSE 注释，否则代理扣着响应头，续接成功了页面仍显示重连中。', pr50BOutage],
      ['同名实例和跨空间协作不能按名称合并。并发 Answerer 以合法登记的独立 Evaluation ID 写入，并发订阅和结束互不影响；超过 1 MiB 的记录在无人读取的慢订阅存在时仍可完成写盘和另一订阅，断开后连续读取 100 次全部一致。旧偶发卡顿未重现，不把压力回归当成已查明根因。', pr50BTests],
      ['观察页不能以概况轮询的记数作为实时接收的总数：真模型 Edge 观测中，SSE 已收到 140 条而上次概况仅有 129 条。应分别标记连续接收数量和记录快照，不用会因轮询延迟而倒挂的进度比例。浏览器第 22 条断线后直接按 after=22 续接，真实记录 352 条（Task Agents 166、Worker 44、Semantic Agents 140、答题首尾 2），刷新后逐条核对序号、种类和身份；内容没有逐条核对，只在刷新前按种类各抽查一条（模型文字、工具调用、工具结果、A2A 消息、验收）；本次任务第一次复核就通过，未自然退回，退回要由脚本化验收覆盖，不能宣称真模型已覆盖。', pr50BRun],
    ],
  },
  58: {
    space: 'Task Board 的后端（backend/entry/taskboard），转交给 Evaluation（backend/evaluation）；Evaluation 里回答的 Task Agents 由 testbed 组装，判分用 harbor',
    prompts: [],
    lessons: [
      ['host 要自己组装 Evaluation，Knowledge Runtime 得先补齐两样：Task Agents 要 Knowledge Runner 的 Gate，Knowledge Runner 要从 Runtime 读一层组织完之后实际生效了什么、接着要组织什么（Outcome），还要把 Semantic Agents 的变更请求翻译成语义层操作。这两样到现在都只有 testbed 的替身，三个空间的提示词也还是临时的。所以 Task Board 把 Evaluation 定成接口，host 先只登记、展示；真的转交只在 testbed 里跑。', boardSurvey],
      ['只用正式组件第一次就跑通了整条路：三个空间都是 host 上发布的组装，工具按空间由 host 挂上（Worker 和语义成员用 taskpack，语义成员另有 semantic，问数用 knowledge），提示词就是蓝图里的底稿。DABstep 第 5 题 6 分 20 秒答出 NL，harbor 判 1 分；2 轮，Worker 被退回补做 1 次，reviewer 复核 5 次，首次构建里语义空间提交的 6 个变更请求全部生效（语义版本 6），asker 在这个版本上问了 5 次再回答。临时底座上摸出来的约定（话题命名、任务契约、问数和复核的分工）搬到正式组装里不用改。', hostRun],
      ['判分要判交来的回答本身：Harbor 的 verifier 读的是 agent 在环境里留下的 artifact，而 fuwalls 的 Worker 不进容器。所以写了一个只把回答原样放到 artifact 上的 Harbor agent，由它交付，再跑任务的 tests/。没有 reward（trial 出异常、verifier 没结果）算出错，不能算 0 分，否则判分本身坏了会被记成答错。', boardRun],
      ['一个 dataset 里的题，现在只靠记忆传经验：testbed 每次 Evaluation 都新建一个语义层，第二题开始时语义层是空的，前一题挖出来的知识它用不上，只能看到记忆里的题目、回答和任务追踪（这次它正确地判断出与本题无关）。要测经验迁移，正式的 Answerer 得让同一个 dataset 的题共用 Knowledge Runtime。', boardRun],
      ['记忆不知道分数：第 49 题答错了（A. NL，应为 B. BE），第 5 题继承的记忆里只写着这个回答，看不出它错了。owner 定了判分结果不写进记忆：写进去，答题方就从判分里学到了东西，测出来的不再是盲测成绩；host 的 Evaluation 交回的记忆只有 Task Agents 自己经历的（#53 PR 3b）。', boardRun],
    ],
  },
  48: {
    space: '真的 Task Agents（agents/taskagents）运行 testbed 组装的群聊（task-lead 主持 asker、tracker、dispatcher，以及跑在 Codex 上、交回前复核方向的 reviewer）；asker 经 host knowledge-tools 按版本问语义层；Worker 是 testbed 的临时 Worker',
    prompts: [['task/moderator.md', 'verified'], ['task/asker.md', 'verified'], ['task/tracker.md', 'verified'], ['task/dispatcher.md', 'verified'], ['task/reviewer.md', 'verified']],
    lessons: [
      ['交回之前的复核光靠提示词保证不了：之前的运行里，主持人会跳过成员独自拍板（第 1 轮的决定和验收都只有 task-lead 发言）。加了 reviewer（方向复核，跑在 Codex 上，其余成员是 Claude Code）后，功能测试按协作逐次核对 reviewer 发过言，没发过就算失败；这次 4 次协作 reviewer 都发了言，意见都对准题目原文：没有限定期间、状态就不过滤，对照口径只作诊断，交付只写国家代码。', reviewerRun],
      ['复核者拿到的必须是原样的决定，不能是转述：第 1 轮第 1 次派发把文档 context/manual.md 写进 sources，被代码拒了，reviewer 当时却判「合规」。一是主持人交给它的是一段转述、没有完整字段，二是提示词没说文档不是数据源。reviewer 提示词改为先要完整决定再复核，并写明文档不是数据源；重跑时它在代码检查之前就指出了这一点，主持人只交来修改摘要时它要了完整决定才放行，第 1 轮一次通过代码检查。真组件的复核环节应由代码把拟定的决定原样交给复核者，不靠主持人转述；格式与权限这类硬约束仍由代码检查，复核者管方向，两者不互相替代。', reviewerRun + '；' + reviewerRunAfter],
      ['复核者每次决定都是新的协作，看不到前几轮自己说过的话，只能看局面：要持续盯住方向，需要固定 session（#52）。另有一个小问题：第一次回复提了必须改的地方，结论却写「方向正确」，提示词补上「有任何一处要改，就是需要调整」；host 的正式组装用改后的提示词跑过，reviewer 退回时结论就写需要调整。', reviewerRunAfter + '；' + hostRun],
      ['语义层里有了文档定义的口径，回答时仍会按自己的理解另选：第 49 题问「欺诈最多的国家」，语义层里两种口径都有节点和综合结论（按笔数 NL 最多，按手册定义的欺诈金额占比 BE 最高），Task Agents 在依据里把两者都写了，却按自己对 top country for fraud 的理解选了笔数，答错。光让 Worker 读手册不够，入口的提示词要讲明：题目里的术语有文档定义时，按文档的定义作答。', boardRun],
      ['派发的 sources 只能写数据源，文档本来就都能用：第 5 题第一次派发把 context/manual.md 写进了 sources，被代码拒绝后才改掉。代码拦住了，但提示词应当直接说清 sources 和文档的分别，省掉这一次重来。', boardRun],
      ['回答必须以语义层为依据，不能靠局面里 Worker 的产出：第 2 次运行，第 2 轮局面里的任务追踪带着 Worker 的工作总结（NL 29,622 笔就写在里面），主持人没请 asker 问语义层就直接回答，答对了但绕过了语义层。已改为：局面里的任务追踪只写覆盖了什么、做到哪一步，不写查到了什么；语义层里有知识时，这次决定一次都没问过就回答，代码拒绝。第 3 次运行，asker 在语义版本 9 上问了 7 次（概况、查找、节点），回答的依据是语义层里的节点和综合节点。', taskAgentsRun2 + '；' + taskAgentsRun3],
      ['首次构建失败不等于做不成，等第 2 轮的一方要重试：第 1 次运行，首次构建的 Semantic Run 没有留下生效的概念和索引，被判失败，Task Agents 随即停止。已改为让 Gate 重试（每次是一个新的 Semantic Run），最多 3 次。', taskAgentsRun1],
      ['首轮的题要在派发时就登记给首次构建，不能等验收完：先做完的 Worker 写入 Work 时别的题还在做，这期间若有旁路整理在跑，它会把这份 Work 当成待整理的领走。已改为派发时就登记（Dispatched），放弃的题从中拿掉（Gate.Dropped，#9 为此允许等待中的构建少掉几个任务）。', '2026-12-24 #39 codex 评审第 1 轮'],
      ['Semantic Agents 交回补做的出口用已有的未解决事项就够，不用新造通道：语义层登记一个证据不足事项（seed-1 只统计了 2023 年 1 月，全量是否仍是 NL 没有 Work 核实），Task Agents 在局面里看到它，判断现有知识不足以回答，派 1 题算全量并写上 covers；Worker 还顺带核对了 1 月子集（NL 2592 笔同样居首）。首次构建里 verifier 按新 Work 把事项 resolve（生效于语义版本 15），之后第 2 轮回答 NL。整条路：交回、派发、验收写入、组织、了结，都不需要 Task Agents 写语义层。', handBackRun],
      ['「回答要以语义层为依据」要按这一次尝试成功读到来判断：只看问数次数，读失败的一次也算问过，被拒后重来的那次协作又看不到之前读到的。已另记成功读到的次数，每次尝试前清零。', '2026-12-24 #39 codex 评审第 1 轮'],
      ['评测在首次构建放行之前停止，不管停在哪一步，都要把首轮的题从首次构建上拿掉：旁路整理避开未就绪构建所等任务的 Work，而停止之后没人再推进这次构建，已验收的 Work 就既不被构建、也不被旁路整理。只在首轮出错时拿掉还不够，首轮做完、构建开始之前因 Gate 出错或 context 取消而停，也会卡住。构建已经开始的，Work 已交给构建，不再拿。', '2026-12-24 #39 第 7 轮评审（codex 额度用完，Claude 子代理评审）'],
      ['同一轮的题一起做时，一道题出错就要停下其他的，并且分清谁是因谁停的：不停下的话，评测已经失败，别的题还在调 Worker、验收、写入，一个卡住的 Worker 会让运行一直不返回。停下的题记「因某题出错而停」；调用方取消的、和同时自己出错的，要记各自的错误，否则真正的错误会丢。Evaluation 的 ID 也只属于一次运行：同一 ID 再跑，会接上上次推进过的首次构建，读到不含这次工作的版本。', '2026-12-24 #39 第 7、8 轮评审（Claude 子代理评审）'],
      ['决定按固定结构交回、代码校验之后，派发写得清楚：第 1 轮只派了 1 题，主体、范围（全表 138,236 行，不过滤）、口径（按 issuing_country 分组计数）都写明，还要求先读手册确认「发卡国」对应的字段。验收理由逐条对照了主体、范围、口径。', taskAgentsRun1],
      ['agent 空间的成员只该有空间给的工具：群聊成员带着 Claude Code 自带的工具，task-lead、tracker 用 PowerShell 翻空的工作目录，tracker 还照局面里写的文档路径去读 context/manual.md（不存在）；task-lead 还把群聊点名的写法 next to= 当成工具调用了一次。正式组装 Task Agents 时应只给它们知识工具（类似 harness 的 ExclusiveTools）。', taskAgentsRun3],
      ['群聊适合 Task Agents：主持人依次请问数、追踪、派发发言，三方能互相补位（追踪指出「38%」的口径不明，派发把它写成第一个任务的前置闸门），最后派 4 个、留 2 个机动，没有超过空闲 Worker 数。', taskRun],
      ['问数要有真正的查询通道：临时空间里问数和追踪只能根据局面描述作答，追踪明确说手上没有每个任务的主体、期间、口径明细。真 Task Agents 要能查询 Knowledge Runtime 的语义层（带版本），并有结构化的任务追踪记录。', taskRun],
      ['问数和派发要分开：派发方案里的第一个任务是「只用现有 86 个节点重算，不新取数」，这本该是 Task Agents 自己问数，不该占用一个 Worker。', taskRun],
      ['派发要以任务包的数据源为边界：派出的任务要求退货台账、红字发票等数据，但局面里没有说任务包是否提供。真 Task Agents 派发前要知道外部测试任务包有哪些数据源和查询接口。', taskRun],
      ['Harbor 的题面写着交付方式（把答案写进 /app/answer.txt），可 Task Agents 不写文件：输入里在题面后加一句「回答会原样写进 /app/answer.txt 交付：只写要交付的内容本身」。真模型两次回答都只交了 NL，没有被写文件的要求带偏。把回答写成 artifact、交给 verifier，是 Evaluation 的事。', harborTaskAgentsRun],
    ],
  },
  52: {
    space: 'testbed 的 DABstep 任务包：13.8 万条支付交易、费率规则、商户资料和手册，查询服务 taskenv 作为 MCP 工具交给 harness',
    prompts: [],
    lessons: [
      ['文档在题面里写成路径，查询工具却按名字找：Task Agents 交给 Worker 的任务写着 context/manual.md，Worker 照着调用 read_document，工具回「没有这个文档，文档有 manual、payments-readme」，下一次才改对。工具已经把可用的名字说清楚了，但任务包里文档的路径和名字应当统一，或者工具同时认路径。', hostRunRelative],
      ['查询接口要在数据所在处计算、只带回结果：数据载入 SQLite，agent 用一条只读 SQL 聚合过滤，每条最多带回 200 行并告知总行数。单个 agent 用 8 次查询、十几秒答出 dev 题，从没有把明细拉进上下文。', toolRuns + '20261220-134152'],
      ['执行环境对数据的描述必须和实际一致：第一版把 CSV 里的 True / False 存成文本，list_sources 却说布尔存成 1 / 0，agent 照着写 has_fraudulent_dispute = 1，得到 0 条欺诈，多查了一次才发现。数据源目录与字段字典是 agent 唯一的依据，载入方式改了要连同说明一起改，并统一类型（布尔一律 1 / 0）。', toolRuns + '20261220-134152'],
      ['题目里的术语要以文档为准，但定义常常埋在别处：DABstep 的「欺诈」按欺诈金额占总金额的比率算，这个定义只出现在手册里费率字段 monthly_fraud_level 的说明中。同一道题，同一个模型跑两次：一次据此答对 BE，一次也算出了比率，最后却按笔数答成 NL。单个 agent 靠每次重读文档不可靠；术语定义应当作为带出处的语义节点沉淀下来，让后续任务直接引用，这正是语义组织和经验迁移要做的。', toolRuns + '20261220-134152、20261220-135038'],
      ['按任务授权要在数据库引擎里把关，不能看语句的文字：testbed 只检查语句以 SELECT 开头，可子查询、CTE 照样能读别的表。正式组件用 SQLite 的 authorizer 逐条语句只放行读取已授权的表。实现时发现：CTE 的读取以空数据库名报告，JSON 表函数以读表报告，函数被拒时 SQLite 给的不是授权错误码，所以「是否被拒」要由 authorizer 自己记下，不能看错误码。', '2026-12-23 #37 单元测试 TestATaskReadsWhatItIsGranted'],
      ['agent 会先读说明再查：三道题都先 list_sources、再读字段字典或手册，之后才查询；欺诈那道题按手册的定义用金额比率算出 BE，答对了。testbed 时同一道题曾按笔数答错，这次的不同是工具描述里说明了术语以文档为准，手册就在 list_sources 列出的文档里。', taskpackRun],
      ['该答「不适用」的题，agent 不会自己弃答：DABstep 第 70 题（某商户是否面临高欺诈罚款）标准答案是 Not Applicable，题目的 guidelines 也写了无从回答时答 Not Applicable，agent 查了 7 次、算出月度欺诈率后答 Yes。Worker 和 Task Agents 的提示词要讲清什么时候证据不足以作答，且这要靠语义层里沉淀下来的术语定义（手册里没有这种罚款）来判断。', taskpackRun],
      ['拒绝要说清原因，agent 才能自己改：agent 一次在 query 里写了两条语句，被拒并告知只能一条，它随即分开查询，没有卡住。', taskpackRun],
      ['工具由任务带来，不是 harness 的权限：agent 只拿到任务包的三个工具（list_sources、query、read_document），不需要开放 shell 或写文件。harness 要做的只是把任务带来的工具接给 agent，并只允许这些工具（Claude Code 用 --strict-mcp-config，不读用户自己配置的 MCP）。', '2026-12-20 实现 harness 的 Request.Tools'],
      ['计算配额里的内存上限不能靠默认值：查询中途要留住的行（排序、去重、物化的 CTE、递归队列）能不能不占内存，取决于 SQLite 把临时数据放在文件还是内存。驱动编译时默认放文件，所以原来就没有超限，但没有一行代码保证它。实测 30 万行、约 300 MB 的排序、物化和去重：默认时进程增长不到 200 MiB，改成 temp_store = MEMORY 后分别涨到 0.6 GB、0.6 GB 和 3 GB。现在由连接显式设置 temp_store = FILE，并有测试守着。这个驱动不做内存统计，SQLite 的堆上限不生效，所以只能这样从源头不让行留在内存里。', '2026-12-24 PR #40 合并后的 codex 评审（#37）'],
      ['任务包的文件要在它自己的目录里读写，并且「校验过」和「用到的」必须是同一份字节：只看路径写法，包里一个指向别处的链接就能让下载写到包外；先校验、后另开文件读，中间文件被换掉，就会用旧清单的指纹记下新数据。改为经 os.Root 访问包目录，建库时边读边再算一遍 SHA-256。', '2026-12-24 PR #40 合并后的 codex 评审（#37）'],
      ['任务包改用 Harbor 任务后，答案从结构上就和 agent 看到的东西分开了：#37 的清单要靠一条条规则挡住答案泄漏（文档不能是带答案的题目文件，也不能是它的副本）；Harbor 里答案和评分规则只在 tests/、solution/，taskpack 只需核对 environment/ 里没有和它们内容相同的文件。', '2026-12-25 #42 与 owner 讨论后改用 Harbor 格式'],
      ['Harbor 任务各自完整，同一个 dataset 的题却共用数据：DABstep 每道题都要那份 23.6 MB 的交易表，各存一份就是题数那么多倍。改为每个文件按 SHA-256 只下载一次进缓存，再硬链接进各任务：10 个任务和缓存共用一份（链接数 11），没有重新下载。正式题有 450 道，这一点更要紧。', '2026-12-25 #42 go run ./cmd/fetch'],
      ['公开基准自带的判分规则不一定挡得住投机：DABstep 官方判分为了接受合理的写法变体，按单词子集匹配，数值只取第一个数、不看正负号，有数字的答案只比数字，于是「NL or Not Applicable」、在答案后附一段说明、只交「Applicable」、把负数写成正数、第 2697 题交「A:13.57」（应为 E）都判对。Harbor 任务的 verifier 检查分两轮指出这些；官方判分原样保留，外面加上「词数和不是数字的词与标准答案一样、每个数的正负号一致」，并用每题的正反例（cases.json）核对：26 个投机答案只用官方判分全被判对，加上检查后全被判错。', '2026-12-25 #42 harbor-verifier-check v1 第 1、2 轮'],
      ['检查记录不能放进任务目录：第 1 轮任务检查要求任务目录里留下检查过程，第 2 轮又指出放进去的 review.md 写着标准答案和得分，会随任务交出去。评审模型前后两轮的要求会互相冲突，要按「答案不随任务交出」这条原则取舍；记录挪到 dataset 层的 REVIEW.md。', '2026-12-25 #42 harbor-tasks-check v1 第 1、2 轮'],
      ['verifier 要先用 Harbor 自己跑一遍：oracle（参考解）10 题都得 1 分，nop（什么都不交）10 题都得 0 分，才能确认判分跑得通，也不会把空交付判成功。没交答案时 verifier 在 result.json 里写明找不到答案文件，再给 0 分。', harborRun],
      ['由数据派生的缓存不要放进数据所在的目录：库原来缓存在包目录里，codex 连着三轮各指出一处新问题：清理旧库误删同名文件，目录检查之后被换成链接，库文件权限放宽，经包内链接误删清单文件。每补一处都牵出下一处，根子在于包目录别人也能写。先改成每个任务在私有临时目录里建库，codex 第 4 轮又指出 Windows 上目录权限挡不住共享 TEMP 的 ACL、数据源名撞上 con 之类的设备名，还是落盘带来的。最后让库根本不落盘：每个任务在进程内存里建库（SQLite 的 memdb，名字随机），挂上后只读，连接关掉就释放；指纹、旧库清理、保留目录名、库被删后的重试、路径的 URI 转义整块删掉。代价是每次打开重建（DABstep 约 0.8 秒），数据源整个占内存。真要缓存时，应放在 host 自己管、别人写不进的地方。', '2026-12-24 PR #40 合并后的 codex 第 2～4 轮评审（#37）'],
    ],
  },
  9: {
    space: '正式的 runtime.Runtime（SQLite）：成员的变更请求经语义空间里的入口提交，Knowledge Runner 读它的 Version、Outcome；testbed 只剩一层薄的帮手（knowledge.go：写入测试用的 Work、以人的身份改数据源、设规则、纠正概念）',
    prompts: [],
    lessons: [
      ['每层的结果改由正式的 Knowledge Runtime 从变更日志和同一版本的语义层推出后，真实运行照样收敛：4 层；第 1 层 8 个新概念各自要求给每个未分类节点分类，按「一个对象加一种任务」合并后 50 项影响成了 27 项，每项带着 8 个原因；第 4 层要求组织的 19 项都组织过、输入没变，Runner 停下，留下 3 个要 Worker 补数据的未解决事项。', krOutcomeRun],
      ['一层的结果只能说这一层的变更做了什么，不能按整个语义层的状态出信号：PR #54 第一版把整层的未分类节点、未入索引节点、跨概念关系、开着的事项都当作信号，评审用两次什么都不改的运行证明，每次运行都被重新要求处理整层早已存在的状态，又因为自己没碰过的事项停在 Waiting；旁路整理永远收不住。Runner 的「输入没变不再交」只在一次运行内有效，跨运行的去重要靠信号只来自这一层动过的对象。', '2026-12-25 PR #54 第 1 轮评审'],
      ['影响要对照快照核实还要不要做：同一层里打开又了结的复核、归并到又被归并的节点、生效后又停用的概念，按单条变更算都会要求白做一遍；分类还要看语义域，概念只能给本域节点分类，跨域的任务做不成。信号要落在真实对象上（节点、语义域、索引），否则和同一对象上的影响合不成一个任务；按条的跨概念信号按索引汇总，正是这里早先记下的经验。', '2026-12-25 PR #54 第 1 轮评审'],
      ['汇总后的信号在真实运行里确实收住了范围：同一次运行第 3 层，没进索引的十几个节点汇总成语义域 D-PAYMENTS 的一项；第 4 层，5 条跨概念关系汇总成索引 X-02 的一项。按条报时同样的状态会是十几个抽象任务。', '2026-12-25 #53 PR 1 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunner/20261225-180253'],
      ['信号按层算，未解决事项要按整次运行算：改成只看这一层的变更后，真模型的一次运行第 2 层登记了 3 个未解决事项，第 3、4 层没再碰它们，最后一层的结果里就没有未解决事项，运行以 Completed 结束，可索引里明明还开着 3 个。契约说的是「这次运行组织过的」：从运行记录里取第一层的起点，按整次运行动过的对象找开着的事项。', '2026-12-25 #53 PR 1 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunner/20261225-174908'],
      ['交给运行的候选不能因为语义空间这一层没碰就丢掉：改成只按这一层的变更出信号后，真模型的一次运行第 1 层只起草了本体（4 个域、9 个概念）、没把任何候选做成节点，于是没有任何要求，运行第 1 层就结束了。Runtime 从运行记录里读出前面各层交出去的候选，还没做成仍有效节点的再交一次。', '2026-12-25 #53 PR 1 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunner/20261225-172629'],
      ['临时组件改对象的名字，会让正式组件认不出自己交出去的东西：替身把首次构建、旁路整理交出去的候选改名成 agent 认识的 N-05，运行记录里存的也就是这个名字，正式的 Outcome 从记录里认不出候选。改为范围里始终用正式的 runtime.CandidateObject，只在渲染给 agent 时显示 N-05。', '2026-12-25 #53 PR 1 功能测试'],
      ['候选节点不是节点：替身把还没做成节点的候选也算作未分类节点，新概念生效时连它们一起要求分类；正式的 Runtime 里候选要先经 AddNode 做成节点，分类只对节点有意义。替身的单元测试按旧做法写，改成正式实现后要先把候选做成节点。', '2026-12-25 #53 PR 1 改 testbed 单元测试'],
      ['按状态判断影响，不按变化类型：变更日志记的是一个请求前后对象的样子，同一个请求里做出又归并的节点记成「创建」，不是「归并」。只看变化类型，归并要求的「重新看关系」就漏掉了；要比较前后是否归并到了别的节点。', '2026-12-25 #53 PR 1 testbed 单元测试 TestKnowledgeChecksChangeRequests'],
      ['变更请求的去重要由 Runtime 做，不能靠 Agent 自觉：关联在别人已经提交过之后，又提交了同一条关系（N-01 supports N-04），被确定性校验拒绝。', krRun],
      ['一个新概念影响哪些节点，要等同一批变更全部生效后再算：替身第一版在概念生效那一刻就算，把同一批里紧接着就归了类的节点也算进去，下一层会白白再分类一遍。', '2026-12-20 #8 单元测试 TestKnowledgeChecksChangeRequests'],
      ['Index 状态信号要有阈值或聚合：替身对每条跨概念的关系都发一个抽象信号，15 条关系里有 11 条触发，第 2 层几乎全是抽象任务。真 Runtime 的信号（#4）要按 Index 汇总，或者设阈值。', krRun],
      ['真的 Runtime 上，确定性校验拦住的正是该拦的：抽象成员在综合结论里引用了已经归并的节点，被拒 4 次（要引用统一实体）。可拒绝结果没有回到提交者那里，成员是自己重读语义层才发现、改成引用统一实体后提交成功的。真系统要把每个变更请求的处理结果回给提交者（#18）。', rtRun],
      ['能从已有记录派生的值，就不该让调用方再填一次：证据的来源版本第一版由调用方填写，只核对了字段名，结果能写进一个 Work 里不存在的版本，按它追不回原字段。已改为字段用"数据源加字段名"指明，版本和位置从 Work 的字段引用派生；同一候选节点重复引用同一字段在写入时拒绝，免得派生出不确定的版本。', '2026-12-20 PR #24 复审'],
      ['一个操作改变了对象的状态，所有引用它的对象都要在同一事务里跟着变，或者拒绝这个操作：归并第一版只改了被归并的节点，活跃索引仍引用这个已不活跃的节点，而索引自己的写入口本来就拒绝这种成员。已改为归并时在同一批操作里把索引改为组织统一节点，做不到就整次归并失败。', '2026-12-20 PR #24 复审'],
      ['拒绝引用已归并节点时，要指明统一节点：修正后重跑，抽象成员又因引用已归并的 N-05 被拒 3 次（两次运行合计）。Runtime 知道 N-05 归并进了哪个节点，拒绝原因里却只说状态不对，成员得自己去找。', rtRun2 + '；' + rtResumeRun],
      ['综合结论以什么为依据，契约要说清：抽象成员把关系（R32、R50、R60）和未解决事项（U-03）当作结论的来源，被拒 4 次，因为 #3 只接受节点作为来源；它还想用一个节点做综合，也被拒。要么在协议里写明只能以两个以上节点为来源，要么让综合结论也能以关系为依据，这要在定契约时决定。', rtRun2],
      ['被打断后接着做，同一个变更请求会再提交一次：重跑里归并成员重提已经生效的综合结论 S-06、S-12，被当作「对象已存在」拒绝。重提应当返回第一次的结果，而不是一个错误，这要靠变更请求的幂等键（#18）。', rtResumeRun],
      ['实际 Diff 靠比对对象提交前后的样子，前提是没改变什么的操作不碰对象：#3 里把节点再归到它已属的概念会被当作错误拒绝，给索引设回同样的节点会刷新更新时间，按前后比对就会把「什么都没变」记成拒绝或修改。已改为这两种操作什么都不动，请求记为 no-op、不产生版本。同理，判断兜圈子的摘要要去掉时间戳，否则同一个对象变回原样也认不出来。', '2026-12-20 #18 实现时的单元测试（TestARequestThatChangesNothingMakesNoVersion、TestTheSameChangeAgainHasTheSameDigest）'],
      ['成员写上读到的版本后，基础版本冲突检查在真实运行里起了作用：两次运行 109 个变更请求全都写了版本；有 3 个被判冲突，都是成员基于版本 0 的判断，要改的节点 N-05 在版本 20 已被归并，拦得对。成员读一次就提交一批，提交时落后十几到二十几个版本很常见，但只有改到的对象被别人改过才算冲突，所以没有误拒。', verRun],
      ['靠日志还原状态，就要先让日志覆盖已有的数据：快照只读变更日志，日志开始之前写进库里的对象在快照里会凭空消失。已改为打开数据库时把日志里没有、或对不上的对象记成一个基线版本。做这个比对时还发现，对象存成 JSON 字节，日志存成 JSON 文本，SQLite 里二者永不相等，按原样比较会把每个对象都当成被改过。', '2026-12-21 PR 复审（#11）'],
      ['读历史版本不该占着写入要用的连接：快照第一版在整个回调里开着读事务，SQLite 只有一个连接，读旧版本期间后台提交只能等到超时。已提交版本在日志里不会再变，快照只需固定版本号，每次读取各自查询。只在两次读取之间写入的测试覆盖不到这种重叠，要让读和写真的同时发生。', '2026-12-21 PR 复审（#11）'],
      ['系统自己写的记录不能和调用方的记录共用一个命名空间：基线版本第一版用固定的 baseline-<版本> 当幂等键，和业务请求共用唯一索引，只要有请求碰巧用过这个键，旧库就打不开。已改为基线没有键，唯一索引只管非空的键；升级时还要换掉旧索引，否则第二个基线会和第一个撞上。', '2026-12-21 PR 再次复审（#11）'],
      ['公开的快照接口里只能有按版本固定的读取：快照上的 Work 查询读的是实时数据，同一个快照里前后两次能查到不同结果，调用方会以为它也锁定了版本。已从快照接口移除，按版本追溯时在内部单独读节点所来自的 Work。', '2026-12-21 PR 再次复审（#11）'],
      ['一批请求里，成员当然知道自己前面的请求做了什么：分类成员以 v0 为基础一批提交，后面的验证正好改到同一批前面刚建的节点，被判冲突 7 次。基础版本冲突要排除提交者自己在这批里的改动；testbed 在成员读的正是这批开始时的版本时，让后面的请求以这批自己最后的提交为基础。正式实现要么把一批作为一个原子请求，要么让提交者的基础版本随自己的提交前进。', evRun],
      ['状态随外部事件变化的对象，要和「最后已知的状态」比，不能只和最初的状态比：证据第一版只拿来源当前版本和读取时的版本比，结果来源回到原版本后证据仍待复核，同一个更新再通知一次又把复核过的证据打回待复核；而先通知来源更新、后记录的证据，因为没有地方记着来源现在是什么版本，被当成有效。已改为 Runtime 记下每个数据源最后一次通知的版本。', '2026-12-21 PR #27 codex 审查（#5）'],
      ['沿依赖图递归的检查要缓存已经通过的节点：依据检查只用了防循环的路径集合，共享依据被反复遍历，一串每个都依据前两个的综合结论会让查询次数成倍增长；建 30 层就卡住了。', '2026-12-21 PR #27 codex 审查（#5）'],
      ['数据源收到过的事要记在数据源上，并由同一个函数套到每条证据上：#14 前几版把「不可读」「被修正」只套给通知当时已有的证据，结果之后记录的证据从有效开始，来源回到证据读取时的版本又把不可读、被修正的证据判回有效。已改为数据源记下不可读的部分，并按版本记下被修正的位置和结构变更的字段：修正属于它发生的那个版本，不属于「当前状态」，第 6 轮先做成换版本就清空，来源换走再换回来，修正过的证据又变回有效。新记录的证据和每次通知触及的证据都经 DataSource.Settle 得出状态；证据还记着触及它的来源变化次数，否则第二次修正若没改动证据的字段，就不算一次变更，基于第一次修正做出的复核能通过冲突检查。', '2026-12-21 PR #28 codex 第 6、7 轮审查（#14）'],
      ['影响识别不能只在变化发生的那一刻做：变化之后才建立的依赖（把待复核的证据链上节点、从待复核节点派生综合结论、建关系、归并、放进索引），当时的遍历看不到，以后也没有通知会再触发。已改为每个建立依赖的操作都检查它依赖的对象是否还在待复核，是就沿新依赖把它和下游列为待复核；是否待复核要在建立依赖之前判断，否则关系的一端经关系传到另一端后，又把关系自己再算一次。', '2026-12-21 PR #28 codex 第 7、8 轮审查（#14）'],
      ['复核结论的名字要说清楚是关于对象还是关于判断：成员把一个早已标为 refuted 的节点复核为 still_holds，理由是「NL 最严重仍为 refuted，状态不变」——它说的是「我上次的判断仍成立」，而 still_holds 在契约里是「对象仍成立」。Runtime 拒绝了，这个复核一直开着。已在协议提示词里写明结论说的是对象本身，refuted 或已作废的对象复核后仍是 invalid。', '2026-12-21 #14 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunnerSourceChange/20261221-223418'],
      ['变化之后才建立的依赖在真实运行里确实会出现：来源变化后，成员从还在待复核的 N-03 派生了综合结论 S-09，Runtime 沿 node N-03 → node S-09 把它列为待复核，成员复算后记为仍成立。只在变化那一刻做影响识别会漏掉它。', '2026-12-21 #14 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunnerSourceChange/20261221-223418'],
      ['未解决事项做成结构化对象后，成员真的在用它接力：一次运行登记了 7 条（重复候选、语义冲突、证据不足、其他），都写明涉及的对象；其中 4 条由别的成员处理并写下依据，比如冲突那条回数据核对后写明「两种口径都与数据相符，不是事实矛盾」。同一条被两个成员先后处理，第二次被拒，拦得对。只存一段文字的旧做法看不出这些。', '2026-12-21 #4 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunner/20261221-231140'],
      ['索引的语义域边界会挡住成员想做的组织：抽象成员两次想把另一个域的综合结论放进本域索引，都被拒（索引只组织本域节点，#3 定下的约束）。提示词里没讲清这个约束，白交了两次；已补上。是否允许索引跨域组织，等真有跨域组织的需求时再定。', '2026-12-21 #4 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunner/20261221-231140'],
      ['不预设目录时，成员按语义域各建了一个根索引，没有拆分层级，也没有每个概念一个：3 个域 10 个概念，3 个索引，各覆盖本域的概念、组织 5 到 7 个节点。层级要等索引里的东西多到需要拆的时候才会出现。', '2026-12-21 #4 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunner/20261221-231140'],
      ['本体版本按提交计，一份草稿要作为一个变更请求提交，v1 才是首轮草稿：testbed 把成员数组里的每个操作各自作为一个请求提交，第一次运行定义 7 个概念、6 种关系类型、修订 1 次，本体就走到了 v14，v1 只是第一个关系类型。正式的 Semantic Agents 起草本体时应把一次起草的概念和关系类型放进同一个请求。', '2026-12-21 #7 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunnerInheritsOntology/20261221-234746 与 20261221-235322'],
      ['带入的本体包被当作起草依据，而不是原样照搬：第二次运行拿到上一次导出的 7 个概念，成员逐个重新定义，source 都写明来自 dabstep-run-1@v14，名称、别名、定义保持一致；同一数据集上全部采用是合理的。复用（reuse）这次没有用到：同一份数据里没有出现新叫法。', '2026-12-21 #7 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunnerInheritsOntology/20261221-234746 与 20261221-235322'],
      ['同一种语义 Agent 按事件写明的任务契约做事，跑下来没有越界：5 个成员共用一份提示词（协议加全部任务契约），一次运行 55 个变更请求，没有一个因为不在任务契约里被拒；被拒的 2 个都是 Runtime 的确定性校验。角色写死在提示词里不是让成员守本分的必要条件，契约和结果校验就够了。', '2026-12-22 #6 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunner/20261222-001147'],
      ['影响范围取决于来源的粒度：testbed 把所有 SQL 查询都记在同一个来源 query 下，改一次这个来源就牵动了 9 个对象，其中多数用的是别的查询。计算结果作为来源时，应以运行记录或查询为单位（来源类型 computation 的位置写运行与输入版本），否则来源变化会把不相干的结论都拖进复核。', impRun],
      ['按请求最终的 Diff 判断要不要做某项检查时，要想到同一请求里新建又改掉的对象：规则「这些节点不得归并为一」的检查第一版只在 Diff 里出现「归并」时触发，可同一请求里新建再归并的节点，Diff 记的是「新建」，检查被绕了过去。testbed 让成员一批提交「建节点、归并」时才暴露出来。触发条件改为按请求的操作判断。', '2026-12-22 #13 testbed 单元测试 TestKnowledgeKeepsToPeoplesRules'],
      ['由日志派生的关系要在整个日志上算，不能只在筛选后的子集上算：纠正记录按运行筛选时，第一版只在这个运行的请求里找「谁撤销了它」，别的运行（比如另一次 KCP 会话）撤销的纠正仍显示为生效，同一个纠正还能被撤销第二次。', '2026-12-22 #13 提交前自查'],
      ['客观事实要能和来源逐项对上，才算没有另建一份账：功能测试每次运行后拿 Runtime.Facts 的计数和变更日志里的请求逐个操作对账（一次 78 个操作全部生效、62 条实际变更、1 次规则纠正），并确认运行记录由 Runtime 保存、已结束。运行记录原先只在 testbed 替身的内存里，进程一停事实就没了。', '2026-12-22 #19 功能测试，backend/testbed/.runs/TestE2EKnowledgeRunnerKeepsToPeoplesRules/20261222-015124'],
      ['替身视图与数据库逐项核对一致：每次运行后核对语义域、关系类型、概念、节点的域、概念与统一节点、关系和综合结论，全部一致；这证明成员提交的变更确实按 #3 的 Schema 落进了 SQLite。', rtRun],
    ],
  },
  32: {
    space: '',
    prompts: [],
    lessons: [
      ['面板要说清哪些「待处理」不是人的事：试用时人看到「待复核对象」，以为要人审核，担心人会卡住流程。复核由 Semantic Agents 旁路做，纠正和 Agent 的提交都不等它。已改名「待 Agent 复核」，并在旁边写明不需要人操作、不阻塞任何流程。人在回路里只观测，面板上每个计数都要写明归谁处理。', '2026-12-23 #12 人工试用'],
      ['纠正的影响要在同一个版本里看得到：在真实库上把 N-03 纠正为被反驳，v60 里除了它自己，以它为一端的 3 条关系和组织它的索引同时列为待复核。语义变更页按对象筛选时这些都在一个提案下，人能看到纠正连带了什么。', '2026-12-23 #12 端到端验证，host 读 backend/testbed/.runs/TestE2EKnowledgeRunnerKeepsToPeoplesRules/20261222-015124 的副本'],
      ['证据链要同时摆出支持和反驳：真实运行里 N-03 有 1 条支持、2 条反驳的证据，反驳的那条按金额而非笔数统计。只列「有证据」看不出结论是否成立，面板把立场、程度、字段、位置和来源版本放在一起，人才能判断该不该纠正。', '2026-12-23 #12 端到端验证'],
      ['只给面板工具的助理能像人一样查图谱、拟纠正：问「N-03 为什么归到这个概念、证据可靠吗、有没有归错的节点」，助理调了 30 多次面板工具（对象、证据链、按概念找节点、纠正记录、变更、纠正模板），答清了 N-03 的归类、三条证据各支持什么，并发现 N-06 是按商户聚合的统计却归在「商户」概念下，拟了一条分类纠正交给人，没有自己提交。一个问题用了约 2.4 万输入、16.6 万缓存读、0.6 万输出 token。', '2026-12-23 #12 助理真模型功能测试（Claude Code 接 deepseek-v4.1-flash，面板工具读真实库的副本）'],
      ['MCP 工具的输入模式要按真客户端校验，一个不合格就丢掉全部工具：没有参数的工具把 properties 写成了 null，Claude Code 拒收整张工具表，却仍报服务器已连接；模型看不到任何工具，把自己的工具调用标记当作文字答了出来。只看输入 token（619，没有工具定义）才察觉。工具表要有测试按 JSON Schema 检查，联调时看客户端 init 事件里实际列出的工具。', '2026-12-23 #12 助理真模型功能测试（Claude Code 接 deepseek-v4.1-flash，面板工具读真实库的副本）'],
      ['给 agent 的工具结果要小于它的 harness 会转存到文件的大小：一次取 40 条语义变更，结果约 60KB，Claude Code 把它存进文件、只给 agent 一个路径，而助理没有读文件的工具，这次查询白做了。结果上限从 60KB 改为 20KB，超出的截断并说明缩小范围再问。', '2026-12-23 #12 助理真模型功能测试（Claude Code 接 deepseek-v4.1-flash，面板工具读真实库的副本）'],
      ['经 API 接入的 Claude Code 要关掉非必要流量，才算真的不走代理：凭证标了直连，模型端点确实绕开了本机代理（NO_PROXY），但 Claude Code 还会经代理访问 api.anthropic.com 做遥测和更新检查；用一个只记录的代理实测，每次运行 2 次。直连时同时设置 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 后为 0 次，回答照常。', '2026-12-23 #12 助理真模型功能测试，按 owner 要求核对模型 API 不走本地代理'],
      ['助理答题时要一直让人看到它还活着：一个问题要几十秒、调几十次工具，模型思考时页面长时间没有变化，人分不清是掉线还是在等。面板在输入框上方常驻一条状态：在想还是在查哪个工具、已用多久、上一步距今多久，事件流断开时明说正在重连。', '2026-12-23 #12 人工试用'],
      ['面板是工作区，不是文章：第一版按固定高度排版，100% 缩放下助理的输入框在屏幕外、要滚整页才够得着，缩到 50% 时图谱和助理不跟着变大、两边全是空白，图例还默认盖住半个图谱。改为填满窗口：图谱和侧栏占满剩下的高度、各自滚动，输入框固定在可见处，中间可拖动并记住宽度，窄屏时上下排列，图例默认收起并记住人的选择。人要边看图边问，两者必须同时在眼前。', '2026-12-23 #12 人工试用'],
      ['评审中途改过的库结构，留下的 testbed 库打不开：#10 评审时 backlog 表加了列，评审前跑出的库在打开时建索引失败。main 没发布过旧结构，不需要迁移；但拿 testbed 库验证 KCP 时要用合并后结构写出的库。', '2026-12-23 #12 端到端验证'],
      ['一个面板看多个知识库时，「先显示上一次的数据」会串库：图谱、列表和 Diff 在条件变化时先留着上一次的结果，换了 Evaluation 就成了把别人的语义层显示在这里，缓存键里带上来源也挡不住。上一次的结果只在同一个来源内沿用，换来源时整页重建、旧请求取消。', issue64Run],
      ['历史版本旁边的记录也要截到那个版本：图谱按版本读了，旁边的变更、对象页的提案仍列出后来的提交，看起来就像历史里有它们。变更按版本截止，切换时也不拿当前版本的结果先顶着；Run 和纠正记录不分版本，看历史时不显示并说明原因。', issue64Run],
      ['旁观的读者也会拖住写入：知识库用 SQLite 的回滚日志，提交要等正在读的读完，最多等 5 秒就失败，所以旁观的一次请求限在 4 秒内。库文件先于表出现，这时打开要当作还没建立，不能报错。', issue64Run],
    ],
  },
  63: {
    space: '',
    prompts: [],
    lessons: [
      ['变更日志能说清改了什么，却几乎说不出为什么：一次运行 59 个变更请求，57 个生效、2 个被拒，Diff 都由 Runtime 比对生成；但只有 1 个请求带了理由，因为协议只要求归并写理由。KCP 要靠理由判断该不该纠正，协议应要求每个变更请求都写理由。', sclRun],
      ['成员提交时不说自己读的是哪个版本，基础版本冲突就无从检查：testbed 只能把当前版本当作基础版本，功能测试里冲突检查实际上没有起作用。正式的 Semantic Agents 提交时要带上读到的版本（与 #11 的一致性读取一起做）。', sclRun],
      ['「有没有变」要按内容判断，不能按字节，判定没变的还要原样写回：第一版逐字节比较对象提交前后的样子，同一个请求里把节点改过去又改回来，只差更新时间，就被记成修改、多升一个版本，库里的更新时间也变了。已改为比较时去掉时间戳，没变的对象连时间戳一起恢复；请求里没有别的变化就是 no-op。', '2026-12-21 PR 复审（#18）'],
      ['幂等键属于第一次用它的请求内容，失败了也一样：第一版按键查请求时跳过了失败的，结果第一次因存储错误失败后，同一个键能提交另一件事并生效。失败可以用原键重试，但换内容必须换键。', '2026-12-21 PR 复审（#18）'],
      ['结果要分两段事务落库时，第二段要重新检查第一段之后发生的事：被拒的请求先回滚、再单独记下拒绝，两次同时提交时，后记的一方撞上唯一键，只拿到数据库错误。已改为第二段先查这个键，已有记录就返回同一份回执。', '2026-12-21 PR 复审（#18）'],
      ['每条出错的路径都要落到一种结果上：修复上一条之后，提交在写实际 Diff 时出错的请求仍然直接返回，回滚正确，却没有失败记录，键也没绑定，恢复后同一个键能提交别的内容。已改为键检查通过以后，事务里任何错误都记为失败；只有键本身查不清或属于别的请求时才不记录。逐条列出所有返回点，比逐个修报告的问题可靠。', '2026-12-21 PR 再次复审（#18）'],
    ],
  },
  44: workerSpace,
  19: workerSpace,
  17: workerSpace,
}
export const promptStates = {
  pending: { label: '待验证', color: '#8d8a7f' },
  verified: { label: '真模型跑通', color: '#7bd88f' },
  revised: { label: '跑后修改过', color: '#ffdc72' },
}

// Relations: [status, what exists, what is missing].
const relationProgress = {
  2: ['partial', '测试运行的事件流是单个组装的运行观测（backend/host/runs.go）；Evaluation 的三个空间由 host 的 /api/evaluations 观测，只读（#50 PR A），观察页在 frontend/src/features/evaluations（#50 PR B）。', '答题 Agent 读不到任务目录的 tests/、solution/ 的隔离，以及在观察页上发现越界读取（#50）。'],
  4: ['todo', '只有取消。', '纠正动作发回 Agent Runtime、写进 Agent 记忆。'],
  6: ['todo', '运行记录已保留在测试运行目录里。', '交给 Producer。'],
  8: ['todo', '', '人类行为记录交给 Producer。'],
  '10-11': ['done', 'host 把已发布的组装组成 Worker 运行组的空间（factory.Assembly），挂上任务包工具，交给 agents/workers（#53 PR 3b）。', ''],
  '10-12': ['done', 'host 把已发布的组装组成 Worker 运行组的空间（factory.Assembly），挂上任务包工具，交给 agents/workers（#53 PR 3b）。', ''],
  '10-13': ['done', 'host 按 Semantic Agents 的约定（semanticagents.Conventional）组装已发布的组装，挂上语义层和任务包工具（#53 PR 3b）。', ''],
  '10-14': ['done', 'host 按 Task Agents 的必填参数（入口、问数实例、问数工具、Worker、Gate）组装已发布的组装（#53 PR 3b）。', ''],
  16: ['done', 'Worker 运行组验收通过后以自己的身份写入知识产出层，写不进别的运行组的 Work（#38，经 Knowledge Runtime，#3）。', ''],
  18: ['done', 'Worker 运行组验收通过后以自己的身份写入知识产出层，写不进别的运行组的 Work（#38，经 Knowledge Runtime，#3）。', ''],
  46: ['done', 'Worker 运行组验收通过后以自己的身份写入知识产出层，写不进别的运行组的 Work（#38，经 Knowledge Runtime，#3）。', ''],
  30: ['partial', 'KCP 按版本读语义层、证据链、Semantic Diff 与运行记录（#12）。', '语义质量指标（#17）。'],
  33: ['done', 'KCP 的纠正入口经 Runtime.Correct 提交，冲突按记录拒绝（#12、#13）。', ''],
  43: ['partial', '组织结果作为变更请求经 Runtime.Submit 校验后原子生效，记入 Semantic Change Log（#3、#18）；正式组装的 Semantic Agents 带着读到的版本提交（#53）。', '更新 Index。'],
  47: ['done', 'Task Agents 一个 Worker 一题派发，不超过空闲 Worker 数（#39）；Worker 运行组一个运行组一次一题，同时做、互不等待（#38）。', ''],
  72: ['done', 'Worker 运行组每题交回工作总结和候选节点，先校验再交给验收；Task Agents 逐份验收，退回的题回到原来的运行组补做（#38、#39）。', ''],
  50: ['done', 'Task Board 把每道题转交给 host 组装的 Evaluation，Task Agents 作答（#42、#53 PR 3b）。', ''],
  51: ['todo', '', '外部测试任务进入 Task Board。'],
  54: ['todo', '', 'Semantic Agents 读取 Ontology、Index、Taxonomy。'],
  55: ['partial', 'Knowledge Runtime 提供按版本一致读取（#11）：一次问数的多次读取用同一个版本。', 'Task Agents 接入，问数时记下所用版本、在合适的地方切换并记录。'],
  56: ['todo', '', 'Producer 提交 Skills，人决定是否产出可移植包。'],
  59: ['partial', '探针的事件契约和入口已有（#15）。', '行为追踪界面发送事件。'],
  61: ['done', 'KCP 界面发送观察、调查、纠正、设规则、撤销事件（#12、#15）。', ''],
  68: ['done', '首轮实际派发的任务都验收写入后，Knowledge Runner 触发首次构建，只构建一次（#9）；之后定时、新增节点或知识变更达量时触发旁路整理，一次一个，主线不等（#10）。', ''],
  70: ['done', 'Knowledge Runner 按层递归，按要求组织的对象继续，满足条件即退出（#8）；每层生效的变更、提议和语义层状态的信号由 Runtime 的 Outcome 给出（#18、#4、#53）；变更影响到的对象由 Runtime 沿依赖识别，作为 verify 任务交下去（#14）。', ''],
  64: ['done', '原子提交时比对提交前后生成实际 Diff，连同变更请求和版本记入 Semantic Change Log（#18，backend/knowledge/runtime）。', ''],
  65: ['done', '实际 Diff 可按版本、Run、对象读取（#18）；经 Knowledge Runner 交给正式组装的 Semantic Agents（#53）。', ''],
  66: ['done', 'Knowledge Runner 分层交给正式组装的 Semantic Agents，总线安静时决定下一层或退出（#8、#53）。', ''],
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

// An object of the architecture, or one the issues propose.
export const objectInfo = (id) => modules[id] ?? extraObjects[id]

// A domain or group's objects, those of the domains it contains and those the issues place in it included.
const scopeList = [...regions, ...groups]
export function objectsIn(id) {
  const scope = scopeList.find((s) => s.id === id)
  if (!scope) return []
  const proposed = Object.values(extraObjects).filter(({ region }) => region === id).map(({ id: extra }) => extra)
  return [...scope.nodes, ...proposed, ...(scope.contains ?? []).flatMap(objectsIn)]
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
coverExactly('Objects', [...Object.keys(modules), ...Object.keys(extraObjects)], Object.keys(objectProgress))
for (const { number, roles } of issues) {
  for (const id of Object.keys(roles)) {
    if (!objectInfo(id)) throw new Error(`Issue #${number} concerns ${id}, which neither the architecture nor the proposals have.`)
  }
}
coverExactly('Relations', connections.map(({ id }) => id), Object.keys(relationProgress))
for (const [id, { sections }] of Object.entries(objects)) {
  for (const [section, list] of sections) {
    for (const [item, status] of list) {
      if (!statuses[status]) throw new Error(`Object ${id}, ${section}, ${item}: unknown status "${status}".`)
    }
  }
}
for (const [id, { prompts, lessons }] of Object.entries(sediment)) {
  if (!objectInfo(id)) throw new Error(`Sediment for ${id}, which neither the architecture nor the proposals have.`)
  for (const [path, state] of prompts) {
    if (!promptStates[state]) throw new Error(`Prompt ${path}: unknown state "${state}".`)
  }
  for (const lesson of lessons) {
    if (lesson.length !== 2) throw new Error(`A lesson for ${id} needs a text and where it was learnt.`)
  }
}
for (const { status } of Object.values(relations)) {
  if (!statuses[status]) throw new Error(`Unknown relation status "${status}".`)
}
