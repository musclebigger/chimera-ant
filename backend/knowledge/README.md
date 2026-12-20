# knowledge

Knowledge Runtime 域（蓝图对象 9）：语义知识层、知识产出层，以及在它们之上做语义组织的 Knowledge Runner。整个域是一个 Go module，域里每个组件是一个包。

包按组件和依赖划分：语义对象是大家都引用的类型；Knowledge Runtime 只依赖存储；Knowledge Runner 只依赖它自己声明的接口，不依赖 agent 的东西，跑语义空间的那一侧在 [agents/semanticagents](../agents/semanticagents/) 里实现这些接口。每个包里一个领域对象一个文件，对象带着自己的状态和改变状态的方法，非法的状态迁移被拒绝；状态是存下来的数据，重启后加载出来接着走。

## 组件

| 包 | 组件 | 蓝图 | issue | 状态 |
|---|---|---|---|---|
| [runner](runner/) | Knowledge Runner：一次 Semantic Run 的递归控制与退出；首次构建、旁路整理的触发；运行事实 | issue 提议，放在 Knowledge Runtime 一侧 | #8 #9 #10 #19 | #8 已实现 |
| [semantic](semantic/) | 语义知识层：Domain、Ontology（概念与关系类型）、Index、Node、Relation、Evidence；每类对象的操作与允许的发起者；确定性校验 | 对象 42 | #3 #4 #5 #6 #7 | #3 已实现 |
| [production](production/) | 知识产出层：每个 Worker 的产出位置，只接受验收通过的写入 | 对象 45、29、28 | #3 #5 | #3 已实现 |
| [runtime](runtime/) | Knowledge Runtime 容器：原子提交与 Diff、变更请求与纠正记录、语义版本、读取、待组织集合、追溯；存储接口，SQLite 实现在 [runtime/sqlite](runtime/sqlite/) | 对象 9 | #3 #7 #10 #11 #13 #14 #18 | #3、#18 已实现（写入口、变更日志、版本、读取、追溯、存储） |

存储用 SQLite：[runtime/sqlite](runtime/sqlite/) 实现 `runtime` 的存储接口，用纯 Go 的驱动 modernc.org/sqlite，不需要 cgo。

## 语义对象与存储（#3）

- **两层，两种对象**：知识产出层的 Work 由 Worker 自己写进自己的产出位置，必须带着 Task Agents 对这份工作的验收（`production.Acceptance`），写入后不可改。语义层的六类对象由 Semantic Agents 组织；Node 不等于候选节点，它追溯到一个或多个候选节点（`semantic.Source`），归并时原节点和来源都保留在统一的节点名下。
- **调用方声明身份**：每次写入都带 `semantic.Caller`（角色加名字）。Worker 只能写自己的 Work；语义层只有 Semantic Agents 能组织，人可以纠正（归类、归并、关联、失效）；Task Agents 什么都不写。身份是否属实，等以后有认证再管。
- **系统 Schema 不带业务**：不预置业务实体类型，关系类型不写死枚举，概念和关系类型都由 Semantic Agents 定义（`DefineConcept`、`DefineRelationType`），已定义的不会被覆盖。Fact、Entity、Claim、Synthesis 是认知类别，不是业务类型。
- **没有通用增删改查**：语义层只有 `Runtime.Submit` 一个写入口（见下一节），一批操作逐条校验（发起者、字段、引用是否存在、对象状态是否允许），全部生效或一条都不写。对象只失效、不删除；还有活着的对象引用它时，拒绝失效。
- **数据库自己也拒绝**：外键保证引用存在；触发器禁止删除任何对象，禁止改写 Work 和候选节点，禁止挪动证据、节点来源和关系的两端。
- **证据追得回原字段**：证据用"数据源加字段名"指明候选节点所依据的一个字段（`semantic.Field`），来源版本和（没另给时的）位置都取自 Work 里记录的这个字段，调用方给不了别的版本；同一候选节点重复引用同一字段，写入 Work 时就被拒绝。
- **归并后索引只引用活着的节点**：归并时，在同一批操作里把组织着旧节点的索引改为组织统一节点；有索引做不到（比如统一节点在别的语义域），整次归并被拒。归并前已有的关系保持原样，改连统一节点和撤销归并属于 #6。
- **追溯**：`Runtime.Trace` 从一个 Node 追到它和归并进来的节点所来自的 Worker、Work、候选节点和字段，以及它们的证据；综合结论追到它所依据的节点。

## 语义变更日志（#18）

Semantic Change Log 记录语义层怎么变化，它本身不是语义知识：不是语义层对象，也不是 Work，不会被再组织。它和语义层在同一个数据库、同一个事务里，分两种记录，用请求 ID 相连。

- **变更请求**（`ChangeRequest`）：Semantic Agents 组织、或人纠正时想要的变化——操作、理由、依据、所属的 Run、基础版本和幂等键。`Runtime.Submit` 是语义层唯一的写入口；每个请求都记下结果（`Request`）：`committed`（生效）、`no_op`（校验通过但什么都没变，比如把节点归到它已经所属的概念）、`rejected`（没通过校验，包括基础版本冲突，记下原因）、`failed`（执行出错）。
- **实际 Diff**（`Change`）：由 Runtime 比较对象在提交前后的样子生成，每个变了的对象一条，带 Before、After 和变化类型（新增、修改、归并、失效），不采信任何人对结果的描述。一个请求里写过、但最后和原来一样的对象不算变化。
- **版本**：生效的请求得到下一个版本（`Version`，从 0 起），它的 Diff 与语义层的改动在同一个事务里提交；记不下 Diff，改动也不生效。no-op、被拒和失败的请求只留下请求和结果，不产生 Diff 和版本。数据库也保证：一个版本只属于一个生效的请求，Diff 只能挂在生效请求的那个版本上，日志不能删改。
- **冲突**：请求写明它基于哪个版本。它要改的对象如果在那之后被改过，请求被拒（`ErrConflict`），需要基于新版本重新提交；它不改的对象不算冲突。基础版本不能晚于当前版本。
- **幂等与失败恢复**：同一个幂等键再提交，返回第一次的结果（`Receipt.Replayed`），不再执行；被拒的仍然是被拒。同一个键提交别的内容被拒绝（`ErrKeyReused`），不记录。基础版本不算内容：被打断后在新版本上重提同一个请求，仍然返回第一次的结果。失败的请求可以用同一个键重试，失败记录保留，不覆盖历史。
- **纠正**：人的请求是纠正（`Correction`），走同一个机制，产生新的 Diff 和版本，之前的记录原样保留；没有审批环节。
- **读取**：按版本之后、请求、Run、对象读 Diff，按 Run、状态读请求。`Change.Digest` 标识对象变成了什么，不含时间戳：同一个对象变回同样的样子，摘要相同，Knowledge Runner 用它识别兜圈子。

## Knowledge Runner：一次 Semantic Run（#8）

一次运行分成若干**层**：一层从把范围交给语义空间开始，到语义空间安静下来为止。层内由 Semantic Agents 自己接力，做语义判断；层与层之间由 Runner 决定，不判断语义、不调用模型。

- **继续**：从 Knowledge Runtime 读这一层的结果（`Outcome`）：实际生效的变更（人在运行中做的纠正也在其中），以及它要求组织的三类来源——变更影响到的对象（由 Runtime 的追溯判断）、语义索引的状态信号（未分类节点积累、跨域关系等，蓝图关系 70）、Semantic Agents 提议下一步组织的对象。一个对象加一种组织任务（分类、归并、关联、抽象）是**一个任务**：几个来源要求同一个任务，只交一次，所有来源都记在这一项里，第一层也一样。交给过某一层的任务，只有在它的输入变了之后才再交：有没见过的变更影响到它，或者有没见过的信号要求它；单凭一条新的提议不会再交。"交不交"和"记哪些来源"分开判断：一个任务要交时，同一层里所有没见过的来源（提议也算）都记在它名下。Runtime 要求全局校验时，下一层覆盖整个语义层。
- **正常结束**：没有要继续的，未解决事项为空是 `Completed`，还有未解决事项是 `Waiting`，留下这些事项。
- **强制退出**（`Forced`）：连续几层没有做出以前没做过的变更（比如合并、撤销、再合并）；层数、时间、轮数、token 用完；被取消；语义空间或 Runtime 出错；运行被发现停在"运行中"（比如进程重启，`Abandoned`）。都留下原因、未解决事项，以及还没做完的范围；被中途打断的层，交给它的和它要求组织的都留下，因为不知道它做完了哪些。
- **判断记录**：每层留下 Runner 的判断（`Decision`）：是否继续、新变更与重复变更各几条、要求组织几项、其中几项与别的来源合并、几项组织过且输入没变而被去掉、为什么。
- **不会卡在 Runtime 上**：每次调用 Knowledge Runtime 都有时限（`Runner.CallTimeout`，默认 30 秒），到时就不再等，即使 Runtime 的实现不理会 context，返回包着 `ErrRuntimeTimeout` 的错误。运行结束或被打断后的收尾（读这一层的结果、保存怎么结束的）在不被取消的 context 上进行，最多两次调用的时限。保存失败时 `Start` 返回错误，同时返回的运行只是内存里的状态，不代表已经保存。
- **迟到的写入盖不掉新的记录**：超时的保存可能之后才落盘。每次尝试运行时，先向 Knowledge Runtime 要一个代次（`Knowledge.Begin`，由持久层原子分配，比这个运行以前的代次都大，与时钟无关）；这次尝试保存的每条记录都带着这个代次和递增的修订号。`Knowledge.SaveRun` 只接受比已保存的更新的记录（`RunRecord.Newer`），否则返回包着 `ErrStaleRecord` 的错误。能迟到落盘的写入，一定来自一次拿到了代次的尝试；重试在它放弃之后才开始，代次更大，所以不论旧写入落在新记录之前还是之后、时钟是否回拨，最后保存的都是新尝试的记录。放弃了 `Begin` 的尝试什么都不写，所以迟到的 `Begin` 拿走再大的代次也挡不住别人：`SaveRun` 不能因为"后来又分配过代次"而拒绝记录。收尾遗留运行也算一次新尝试，同样先要代次。
- **派发的就是记录的**：交给语义空间的第一层，就是 Run 记录的、合并过同一任务的那一份。
- **幂等与接续**：同一个 Run ID 再次 `Start`，已结束的原样返回、不再运行；同一个 Runner 里正在运行的拒绝（`ErrActive`）；记录停在"运行中"而没有在运行的，收尾为 `Abandoned`。`Resume` 用一次已结束运行留下的范围开一次新运行，记录里连着前一次。

- **资源记录与预算**：语义空间每次安静时报告这次运行已用的轮数和 token，记在每一层（`Layer.Used`）和退出里（`Exit.Used`）。`Budget` 限制层数、轮数、时间、无进展的层数和 token；token 由 harness 上报（`harness.EventUsage`，目前只有 Claude Code 上报），`Budget.Tokens` 为 0 表示不限，留给不上报用量的 agent。层中途超过 token 预算，语义空间立即停下。

`Run` 是聚合对象：状态只能通过 `OnIdle`、`Interrupt` 改变，状态不允许的迁移被拒绝；它只做判断，不碰 IO。`Runner` 执行 Run 的决定，每一步之后把 `RunRecord` 交给 Runtime 保存；`RestoreRun` 从记录接着走。Runner 需要的 Runtime 能力（`Knowledge`）和语义空间（`Space`）是它自己声明的接口；语义空间由 [agents/semanticagents](../agents/semanticagents/) 实现。

## 依赖

```
runner  ──声明接口──▶  由 runtime、agents/semanticagents 实现
runtime ──▶ semantic、production、存储接口 ◀── runtime/sqlite 实现
```

`knowledge` 不引用 `agents` 和 `components`；host 把它们接起来。

## 测试

```sh
cd backend/knowledge && go test ./...
```
