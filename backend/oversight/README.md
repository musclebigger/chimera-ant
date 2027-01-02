# oversight

人类监控域（蓝图里的 Agent 行为追踪、Knowledge Control Plane、人类行为记录层）的后端代码。目前有 Agent 行为追踪、人类行为记录层和 Knowledge Control Plane。

## Agent 行为追踪（#50）

[agenttrace](agenttrace/) 是 Evaluation 记录的事件契约和读法：人从这里看三个空间做了什么，只读，不推断。

- **事件契约**：`Event` 带 Evaluation、空间、协作、轮次、Agent 实例、序号、种类、时间和内容。来源说不出的字段留空：回答过程自己的事件没有空间，协作自己的事件没有轮次。序号由写记录的一方按写入顺序给出，时间只供显示。Task Agents 的业务事实种类以 `taskagents.` 开头，内容是 `FactData`。
- **读记录**：`Read` 逐行读，遇到截断、损坏或序号不对的行就停下，保留之前的部分并说明原因；读到 `answer.ended` 才算完整（`Record.Complete`）。旧记录里没有序号的事件按行号补上。
- **组织**：`Summarize` 按事件自己说的空间、协作、轮次和题组织，说不出空间的单独放，不猜归属。

HTTP 入口在 [host](../host/)（`/api/evaluations/...`）；观察页在 [frontend/src/features/evaluations](../../frontend/src/features/evaluations/)，Task Board 仅提供跳转。仍然只读，不把回答结束当作判分终态。

## Human Behavior Trace（#15）

[trace](trace/) 是一个探针：记录人在两个控制平面上怎么观察、调查和干预，不干扰它们。Producer 从这里提取可复用的经验。

- **统一的事件契约**：两个控制平面（`agent-trace`、`kcp`）用同一种 `Event`：事件 ID、操作者、评估运行、控制平面、行为类型、操作对象（带版本）、操作时在看的记录（Trace、Run、Diff、Evidence 等）、理由、正式结果、时间。
- **行为类型**：观察（`observed`）、调查（`investigated`）、结果纠正（`corrected`）、补充规则（`rule-added`）、撤销（`revoked`）。只有后三种是反馈（`Kind.Feedback`），必须指向它产生的正式记录（Knowledge Runtime 的纠正记录，或运行纠正的记录）；观察和调查不产生正式记录，也不表示认可。
- **理由不推断**：人说了理由才记 `Said(text)`，没说就是 `Unknown`，契约不接受「没说却有内容」的理由。
- **引用而不复制**：事件只用稳定 ID 引用 Agent Runtime Trace、Semantic Diff、纠正记录和证据，不复制它们的内容。纠正是否生效、是否被撤销，以纠正记录为准；纠正的生效和审计不依赖探针。
- **不阻塞、可观测**：`Recorder` 收下事件立即返回，后台写入 `Store`；同一个事件 ID 只存一次，同 ID 不同内容的被拒。排队满了、存储出错、记录器已停止，都不会让记录方失败，而是计入 `Health`（并列出最近的丢失）。`Unrecorded` 用正式记录对账，找出探针漏记的结果（正式记录带版本时按版本比对）。存储打不开时，记录器接在 `Unavailable` 上：什么都不存，每个事件都计为丢失，使用它的服务照常运行。
- **存储**：[trace/sqlite](trace/sqlite/) 把事件存在 SQLite 里，按发生时间（同时发生的按收到顺序）读取，可按操作者、运行、控制平面、行为类型、对象、正式结果筛选。

HTTP 入口在 [host](../host/)（`/api/trace/...`）。

## Knowledge Control Plane（#12）

[kcp](kcp/) 是人看语义层的面板：帮人理解、发现并纠正 Semantic Agents 的语义判断问题。它不是知识库的增删改查页面，也没有自己的存储：读给它的 Knowledge Runtime，纠正走 Knowledge Runtime 唯一的纠正入口。界面在 [frontend/src/features/kcp](../../frontend/src/features/kcp/)：面板就是知识图谱，Semantic Diff、纠正记录、Semantic Run 和待处理的事都在图旁，选中一条就在图上标出它涉及的对象；对象页是从图谱下钻进去的详情。

- **人在回路中观测，不是审批关口**：Agent 的合法提交直接生效，面板什么都不挡；它只看语义，看 Semantic Run 的记录，但不派发任务、不推进或结束 Evaluation。开着的未解决项和待复核对象由 Semantic Agents 旁路处理，不需要人操作。
- **一次读一个版本**：每次读取都在一个语义版本上（默认最新），返回写明版本；历史版本按原样读出（#11），只读。
- **按范围逐层找**：语义域用来导航，概念、关系类型、索引、节点、关系、证据、规则、未解决项可按语义域、索引（连同下级索引）、概念逐层筛选；范围对某类对象不适用时拒绝，而不是悄悄忽略。不默认画全量图谱，节点只带它的局部关系。
- **知识图谱**：范围里的节点，或以一个节点为中心逐步展开（关系、归并、综合依据各算一步，最多 3 步），连同它们归入的概念和彼此之间的边；有节点数上限，超出时说明只画了一部分。前端用 Cytoscape.js 力导向布局画出，节点按 Fact、Entity、Claim、Synthesis 区分，被反驳、未分类、已归并、已失效各有样式。
- **证据链下钻**：节点追到归并进来的节点、来自的 Work 和候选节点、关联的证据（支持或反驳及程度、有效性、来源可读性）和读取的字段、位置、来源版本；综合结论逐层追到所依据的节点；关系追到它的证据和两端（`Runtime.TraceAt`、`TraceRelationAt`）。索引给出所读版本上的组织状态，按 `Runtime.IndexState` 的口径计数。
- **Semantic Diff 是观测入口**：每个提案（Semantic Agents 的组织或人的纠正，包括无变化和被拒的）连同理由、依据、结果和实际 Diff，可按 Semantic Run、结果、版本区间、对象、种类、变化类型筛选。只按对象筛选时，操作里点名它而没改动它的提案（比如判定一个叫法就是已有概念）也在内。
- **一个面板，几个来源**：面板读给它的 Knowledge Runtime，不管它是哪个库的。host 用它看服务自己的知识库，也用它只读地看每次 Evaluation 的语义层（#64）；后者不接受纠正、没有助理，看它的行为也不进 Human Behavior Trace，因为事件契约还说不出对象属于哪个库。前端的缓存、链接和请求都按来源分开，旧来源迟到的响应不会显示在新来源上。
- **助理**：[kcp/tools](kcp/tools/) 把人在面板上能做的给面板助理，作为 MCP 工具：概览、按范围找对象、对象详情与证据链、图谱、Semantic Diff、纠正记录、纠正契约，以及「提议纠正」。提议只经校验（类型、操作、字段）后交还给人，不会提交；助理没有别的工具。它的提示词在 [kcp/tools/assistant.md](kcp/tools/assistant.md)。助理由 host 在 factory 之外运行。
- **纠正只有一条路**：纠正写明人、幂等键、类型、对象、理由、依据和操作，基于人看到的版本经 `Runtime.Correct` 提交；冲突按记录拒绝，不覆盖后来的变更。每种纠正能用的操作和能作废的对象来自 `runtime.CorrectionContracts`，面板给出每个操作带全部字段的空白模板。前端在人看对象、展开证据链、纠正时向 Human Behavior Trace 发事件。

## 测试

```bash
go test ./...
```
