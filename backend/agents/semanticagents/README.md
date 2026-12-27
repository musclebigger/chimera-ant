# semanticagents

Semantic Agents 空间（蓝图对象 39）为 Knowledge Runner 运行的那一侧：实现 [knowledge/runner](../../knowledge/runner/) 声明的 `Space` 接口。

空间是一条总线。Knowledge Runner 在空间里的入口是一个**不调用模型**的实例：

- 一层开始时，入口把这一层的对象按组织任务（分类、归并、关联、抽象）发布到对应的话题，没有任务的发到 `Topics[""]`；订阅这些话题的 Semantic Agents 接手，它们的发现又是新的事件，按订阅接力。
- 一波里没有人再发布，总线唤醒入口。入口问 Knowledge Runner 下一步：有下一层就发布下一层，没有就收尾。入口不订阅任何话题，所以只会在总线安静时被唤醒，不会在中途结束协作。

```go
space := &semanticagents.Space{
    Assembly: a,                 // 总线风格的组装，话题的发布者里有 Entry
    Entry:    "runner-entry",    // 入口实例的名字：Space 自己登记它
    Topics:   map[string]string{"": "nodes.new", "classify": "tasks.classify"},
    Render:   render,            // 把发到一个话题的对象写成订阅者收到的事件
    Intake:   "runtime-intake",  // Knowledge Runtime 的入口实例：Space 自己登记它
    Changes:  runtime,           // 入口把变更请求交给它
    Tasks:    map[string]string{"classifier": "classify"},                // 每个成员被派的任务
    Receipts: map[string]string{"classifier": "receipts.classifier"},     // 被拒的请求回给成员的话题
}
runner := &krunner.Runner{Knowledge: runtime, Space: space, Budget: budget}
```

- **任务契约**（#6）：设了 `Contracts` 时，没有契约的任务不派发；成员是同一种 Semantic Agent，按事件写明的任务契约做事，它们的变更请求由入口按契约检查后再交给 Knowledge Runtime（见下面「变更请求的入口」）。
- **轮数**：每次运行把 Knowledge Runner 给的轮数设为协作的 `MaxRounds`；用完时返回包着 `knowledge/runner.ErrRoundsExhausted` 的错误。
- **用量**：已开始的轮次（入口的也算）和成员的 harness 上报的 token（`harness.EventUsage`）累计起来，每次安静时交给 Knowledge Runner，结束时一并返回。超过 token 预算时立即取消协作，返回包着 `knowledge/runner.ErrTokensExhausted` 的错误。
- **登记**：入口登记在 Space 自己的注册表里，和 `Assembly.Harnesses` 里的实例放在一起；传进来的注册表不变。
- **Knowledge Runner 出错**：入口这一轮以永久失败结束，协作随之失败，Knowledge Runner 把运行记为失败退出。
- **发不出去的层**：`Render` 出错时运行失败；它不能写 `</publish>`，也不能写出一行会被总线读成事件的文字（`collaboration.ReadsAsEvent`）：Space 发布前检查，写了就让运行失败。入口写的东西被总线拒绝时（比如入口不是那个话题的发布者），入口也以永久失败结束，不会把这一层当成做完了。

## 按约定组装（#53）

`Conventional(a, entry, intake, rt)` 从一份按约定排好的总线组装读出空间，在 Knowledge Runtime `rt` 上运行，不用逐项填上面那些字段：

- 入口 `entry` 是 Knowledge Runner 的实例，`intake` 是 Knowledge Runtime 的入口实例，都由 Space 自己登记；
- 入口把没有任务的对象发布到 `nodes.new`（`TopicNew`），把某项任务的对象发布到 `tasks.<任务>`（`TopicTasks`）；`TaskContracts` 里的每项任务都要有这样一个话题，也只能是这些任务；这些话题和 `nodes.new` 只由入口发布，入口不订阅任何话题（它把听到的当成一层原样回出去）；
- 成员订阅哪个 `tasks.<任务>`，就被派那项任务，一个成员只能订阅一项任务的话题，每项任务至少派给一个成员；入口和入口实例不是成员，不订阅任务话题；被派了任务的成员都要发布到 `changes`；
- 订阅 `nodes.new` 的成员要被派了能加节点（契约里有 `add node`）的任务，新候选才能做成节点；
- 成员把变更请求发布到 `changes`（`TopicChanges`），只有入口实例订阅它；每个成员在 `receipts.<成员>`（`TopicReceipts`）上听回执，这个话题只由入口实例发布；成员名因此要能写进话题名：在 host 里话题名只能用小写字母、数字和 `_.-`，`Classifier`、`分类员` 这样的成员名没有合法的回执话题；
- 任务契约用 `TaskContracts`：五项组织任务各自的提示词片段（`semantic/tasks/<任务>`）和允许提交的操作；每个成员的提示词里要有它那项任务的契约片段，层里要它按这份契约做；
- 每层的对象按 `rt` 最新版本写给成员：候选写成 `runtime.CandidateObject` 的名字，带上陈述、种类和证据字段（`{"Source", "Name"}`，原样抄）；节点、概念、关系类型、关系、证据、证据关联、索引、未解决事项、语义域、数据源、人工规则写明它们是什么，几种对象（连同同名的候选）同一个 ID 时都写出来；原因写明是新候选、哪个成员提议、哪条变更影响到、哪项复核（连同从积压里取出的复核）、哪个开着的事项、语义层的哪种状态。成员和 Worker 写的文字里的 `<` 换成全角，不会被总线当成标签或事件。读语义层出错时这一层写不出来，运行失败。

不合约定（话题不是某项任务的、某项任务没有话题、任务话题或 `nodes.new` 不是只由入口发布、任务话题没有成员订阅、被派了任务的成员不发布到 `changes`、入口订阅了任何话题、入口实例订阅了任务话题、回执话题不是只由入口实例发布、成员订阅了多项任务的话题、入口不发布 `nodes.new`、`nodes.new` 没有订阅者或订阅者的任务不能加节点、入口实例不订阅 `changes`、别人也订阅 `changes`、成员的提示词里没有它那项任务的契约）时，每个问题只报一次，`Conventional` 拒绝并逐条写明。发布变更请求的成员是否都有回执话题，开跑前由 `Organize` 照常检查。

成员读语义层用 `ServeLayer(ctx, rt, inherited, in, out)`：经 MCP 提供只读工具，每个工具都读 `rt` 的最新版本；`inherited` 是带入的本体包所在的文件，空字符串就是没有。

| 工具 | 作用 |
|---|---|
| `semantic_overview` | 全貌：语义域、关系类型、概念、节点、关系、证据关联、开着的待复核、在用的索引、开着的未解决事项；`inherited` 文件在时，还有带入的本体（只供起草，没有生效）；本体包读不出来（比如正写到一半）时写明原因，语义层照常给出 |
| `semantic_get` | 按 ID 读对象（同一 ID 的各种对象都读出，连同同名的候选，也能读数据源），连同相连的关系、证据关联（节点和关系的）、归并进来的节点，以及这个 ID 下各对象自己开着的待复核；候选按 `work/candidate` 的写法读出陈述、种类和证据字段 |
| `semantic_rules` | 人设下的、在这个任务、语义域、概念下生效的规则 |

host 以 `host semantic-tools` 启动它。

## 变更请求的入口（#53）

设了 `Intake` 时，Space 还登记 Knowledge Runtime 在空间里的入口实例，和 Knowledge Runner 的入口一样不调用模型。它订阅成员发布变更请求的话题（组装里决定），收到请求后：

1. 按 `runtime.ParseSubmissions` 读：发布的内容必须正好是一个 JSON 数组，每个元素是一个变更请求（`runtime.Submission`），操作用 Knowledge Runtime 的操作编码写（动词加字段，和 SCL 记账的写法相同）。
2. 按 `Tasks` 找到提交者被派的任务，用 `Contracts.Check` 检查每个操作的动词。
3. 经 `Changes.Submit` 提交（正式的是 `runtime.Runtime`），提交者是这个成员（`RoleSemanticAgents`），请求记在这次运行名下。幂等键由入口生成：运行、成员和成员写下的请求（包括 base，字段顺序不计）的摘要。同一段事件再投递一次，得到第一次的结果；被拒后换了 base 重交，是一个新请求，不会回放上次的拒绝。
4. 同一次发布里，每个请求都从它写的版本起，沿着这批自己连续提交的版本往后算，免得和自己刚提交的请求冲突；中间夹着别人的提交就停在它之前，别人的改动仍按冲突查出来。没改变任何东西的请求不算提交。

被拒的请求（格式不对、契约不允许、Knowledge Runtime 拒绝）逐条写明原因，发布到 `Receipts` 给提交者的回执话题，把它唤醒去改；全部生效时不发布，不多占轮次。总线上发布者听不到订阅者的回复，所以回执必须经话题。回执里成员和 Knowledge Runtime 写的文字里的 `<` 换成全角，免得被当成总线的标签、让回执丢掉。同一个成员在一波里发布了几次，按一批算：统一编号、一起改基准，回执合成一份。入口自己的回执被总线拒绝时（`<error>`），它以这个原因取消整个协作，运行失败。开跑前检查：每个往入口发布的成员都有自己的回执话题（入口发布、只有它订阅）；设了 `Contracts` 时，每个这样的成员都在 `Tasks` 里有一个带契约的任务，否则拒绝运行。

Knowledge Runtime 执行不了请求（不是拒绝，而是出错）时，那不是成员能改的：入口以这个原因取消整个协作，`Organize` 返回包着它的错误，Knowledge Runner 把运行记为失败。

## 测试

```sh
cd backend/agents/semanticagents && go test ./...
```

单元测试用脚本化的成员：每层按任务发到对应话题、总线安静时才问下一步并报告用量、轮数用完时报告、token 超过预算时立即停下、Knowledge Runner 出错时协作失败、Render 出错或写出标签、像事件的行时运行失败、层被总线拒绝时运行失败。按约定组装用真的 SQLite Knowledge Runtime 测：从话题读出入口的话题、成员的任务和回执；不合约定的几种情况被拒并写明；每层对象按 Runtime 写给成员（候选的名字、陈述、证据字段，标签当文字；每个对象只写一次，同 ID 的几种对象都写出，原因写明成员的提议、语义层的状态、影响到它的变更、开着的事项、来源变化打开的复核）；脚本化的成员经入口把候选做成节点并归类，下一层把没进索引的语义域交给抽象成员，运行正常完成。读语义层的工具读到最新版本：全貌、对象、候选、规则、带入的本体。入口用脚本化的 Knowledge Runtime 测：请求记在运行和成员名下、同一批内的基准版本（中间夹着别人的提交时不越过它）、幂等键按成员写下的请求算、只把被拒的和原因回给提交者、回执里的标签当文字、全部生效时不回、格式不对和契约不允许的不交给 Knowledge Runtime、Knowledge Runtime 出错时运行失败、回执话题或任务没配齐时拒绝运行。真模型的功能测试在 host（`TestE2ETaskBoardEvaluates`）：Semantic Agents 是 host 上按约定发布的组装，在一次 Evaluation 里和 Knowledge Runner、Task Agents、Worker 运行组一起跑。
