# taskagents

Task Agents（蓝图对象 48）：做一项评测任务的 agent 空间。它们问 Knowledge Runtime 的语义层（关系 55）。现有知识能回答的，自己回答；回答不了的，派给 Worker 运行组去查：一个 Worker 一题，不超过空闲的 Worker 数。Worker 交回的工作逐份验收，验收通过的才写入。第 2 轮要等语义层首次构建完成（经 Knowledge Runner 的 Gate，#9）。

空间由组件管理的工厂组装（`factory.Assembly`），和 Semantic Agents 一样。

这个包不看协作方式：它把组装交给 `factory.Build`，用 `runner.Collaborate` 从入口实例开始跑一次协作，读入口交回的回答。所以主控（Messages）、群聊、总线，以及以后加进 collaboration 的协作方式，只要遵守「协作从入口开始、返回入口的回答」，都能直接用。对空间的要求只有两条，而且都是组装的内容：
- 入口实例的回答末尾写 `<decision>` 块，靠入口的提示词来教；
- `Askers` 里的实例在组装里存在。

总线的入口在中途被唤醒时一回复，整个协作就结束，这是总线自己的规则：入口如果是调用模型的 agent，它得懂得只在最后交回决定。

## 分工

- **agent 做判断**：问什么、现有知识够不够回答、派发什么、一份工作做没做够。
- **代码管必须成立的事**：
  - 每个决定都按固定格式交回，先校验再执行；
  - 派发数不超过空闲 Worker 数；
  - 一次决定的问数不超过上限；
  - 语义层里有知识时，回答必须以它为依据：交回回答的这一次尝试没有成功读到语义层，回答就被拒绝；
  - Worker 的候选节点只能依据这道题被授权的数据源、这些数据源的字段字典，或者任务包里的文档（文档按路径，或者按任务包工具里的文档名，`taskpack.DocumentName`）；
  - 不用任务没被授权的数据源；
  - 首次构建放行之前不进入第 2 轮；
  - 验收通过才写入。

决定不合格时，把原因告诉空间，让它重新给出，最多 3 次。

```go
e := &taskagents.Evaluation{
    ID:       "dabstep-q5",
    Space:    taskagents.Space{Assembly: a, Entry: "task-lead", Askers: []string{"asker"}},
    Workers:  workers,       // Worker 运行组（#38），实现 taskagents.Workers
    MaxAsks:  200,           // 问数上限
    TaskType: "支付数据分析", // 任务类型
    Memory:   nil,           // 记忆继承：上一次运行的 Result.Memory，nil 从头开始
    Knowledge: rt,           // 知识访问范围：问哪个 Knowledge Runtime 的语义层
    KnowledgeTool: func(k taskagents.Knowledge) harness.Tool {
        return harness.Tool{Name: "knowledge", Command: host, Args: []string{"knowledge-tools",
            "-knowledge", db, "-version", fmt.Sprint(k.Version), "-max-asks", fmt.Sprint(k.MaxAsks), "-usage", k.Usage, "-reads", k.Reads}}
    },
    Gate:   &krunner.Gate{Runner: rn, Builds: rt},
    Rounds: 5,
}
res, err := e.Run(ctx, taskagents.Task{Question: q, Package: pkg, Sources: granted})
```

## 必填参数（关系 10-14）

| 参数 | 字段 | 含义 |
|---|---|---|
| 可用 Worker 运行组 | `Workers` | 空闲数（`Idle`）、做一道题（`Do`）、验收后写入自己的 Work（`Write`）。接口由这个包声明，Worker 运行组（#38）实现 |
| 问数上限 | `MaxAsks` | 一次决定最多问语义层几次，每调用一次知识工具算一次。是上限，不必问满。决定被拒后重来的那次尝试是一次新的协作，额度重新算 |
| 任务类型 | `TaskType` | 空间是为这种任务组装的；任务包的 `task_type` 不一致就拒绝。提示词由组装按任务类型绑定 |
| 记忆继承 | `Memory` | 上一次运行留下的记忆（题目、回答、依据、各任务的追踪记录），带进第一轮；nil 表示不继承，做对照评测时用 |
| 知识访问范围 | `Knowledge`、`KnowledgeTool` | 问哪个 Knowledge Runtime 的语义层，以及问数用的工具 |

另有：
- `Rounds`：最多几轮，最后一轮只能回答，也就不再问 Worker 的空闲数；
- `Space.Askers`：问语义层的实例，至少一个，而且必须是组装里的实例。

## 一次运行

1. 每一轮开始，代码把当前局面写给空间：题目和作答要求、任务包里本任务能用的数据源和文档、语义层的版本、空闲 Worker 数、之前各轮的决定、任务追踪，以及继承来的记忆。
   - 任务追踪只写每道题覆盖了什么、做到哪一步（主体、范围、口径、要查什么、状态、退回次数），不写 Worker 查到了什么，也不写退回原因（原因里可能引用查到的结果）。
   - 原因：Worker 的工作总结只用来验收；查到的东西要等写进知识产出层、由 Semantic Agents 组织进语义层之后，从语义层问出来。
2. 语义层不是空的时候，`Askers` 拿到知识工具，固定在一个语义版本上读：第 2 轮读首次构建放行的那个版本（之后提交的内容 Gate 没核对过），其他轮读这一轮开始时的最新版本。回答时记下读的是哪个版本（`Result.Version`）。成功读到的次数另外记。被拒后重来的那次尝试是一次新的协作，看不到之前读到的内容，所以每次尝试用各自的计数文件：问数额度和成功读到的次数都各算各的，上一次尝试留下的锁或迟到的写入也影响不到下一次。
3. 空间在回复末尾写 `<decision>` 块，二选一：
   - 回答：`{"answer": …, "basis": …}`；
   - 派发：`{"dispatch": [{"subject", "scope", "measure", "brief", "sources"}], "basis": …}`。
4. 派发的题同时交给 Worker，一个 Worker 一题。每份工作总结单独验收，空间交回 `{"verdict": "accept" | "return" | "drop", "reason": …}`：
   - **accept**：Worker 随即写入，带上 `production.Acceptance`，验收人是空间的入口实例；
   - **return**：只把这一份退回给原来的 Worker 补做，带上退回原因，每题最多退回 2 次；
   - **drop**：结束这道题。

   有两种工作不经空间验收，直接带着原因退回（次数用完就放弃）：
   - 候选节点不符合 Node Contract 的（`production.NewWork` 会拒绝的）；
   - 依据了这道题没被授权的数据源（或者它的字段字典）的。
5. 第 1 轮的题在派发时、还没有任何 Work 写入之前，就全部登记给 Gate（`Dispatched`），这样旁路整理不会领走它们的 Work，它们归首次构建；第 1 轮放弃的题用 `Dropped` 从中拿掉。第 1 轮中途出错、运行停止时，首次构建跟着停下：首轮还在等的题一次全部拿掉（包括已验收的，在同一个修订里，别人不会看到只拿掉一部分的构建而开始构建），已写入的 Work 交给旁路整理去组织。第 1 轮的题都结束后，有验收通过的，就 `Advance`。首次构建放行之后才进入第 2 轮；别人正在做这次构建，或者已经领走、还没记成构建中的（这时它还是等待状态，但不说缺哪份 Work），就隔一秒再看一次，直到有结果，可以随 context 取消。构建失败就让 Gate 重试（`Retry`，每次是一个新的 Semantic Run）。次数按 Gate 记下的尝试次数算，不管是谁试的，总共最多 3 次：Gate 只按 Task Agents 看到的那个失败构建、在次数上限之内重试，别人已经抢先重试的，就照它现在的样子等下去；3 次都没放行，运行就以错误结束。第 1 轮没有任何题验收通过时，没有可构建的，直接进入第 2 轮。
6. `Result` 里有回答、依据、语义版本、轮数，以及每道题的追踪记录：主体、范围、口径、要查什么、数据源、Worker、状态（dispatched、returned、accepted、dropped）、每次退回的原因、工作总结、结论。

## 问数的知识工具

`Knowledge` 是 Task Agents 自己的只读知识工具，以 MCP 提供（`ServeKnowledge`；host 以 `host knowledge-tools` 启动）。它固定在一个语义版本上读 Knowledge Runtime（`At`），之后提交的内容看不到：

| 工具 | 作用 |
|---|---|
| `semantic_overview` | 语义域、概念、关系类型，节点按状态计数 |
| `semantic_find` | 按关键词或概念找在用的节点（已归并、已作废的不列），最多 50 个 |
| `semantic_node` | 一个节点：陈述、概念、核实状态、归并进来的节点（整条归并链上的）、它所综合的节点、它参与的关系、证据（这些节点的证据，数据源的字段、位置、来源版本、原文） |

一次决定的问数记在一个文件里，这次决定的成员启动的每个工具服务一起计数。每次计数都用锁文件跨进程加锁，同时问也不会超额。用完后拒绝再问，并提示根据已问到的给出决定。成功读到的次数另记（`Reads`）。证据会写明是否仍然有效：有效、待复核（来源变了，还没核对）、已不成立。结果最多 20 KiB，超过就截断并说明。

## 还没有的

- **Skills**：组件管理还没有 Skills，「任务类型决定加载哪套 Skills」现在只体现在提示词上。
- **跨轮次的对话记忆**：每次决定是一次新的协作，前面问到的内容靠代码写进局面（之前各轮的决定、任务追踪）带下去，不靠 harness 延续对话。
- **Semantic Agents 交回补做任务的出口**：需要语义空间一侧配合。
- **追踪记录的持久化**：追踪记录在 `Result` 里交给调用方，还没有存进 Knowledge Runtime。
- **由 Task Board 转交的任务**（#42）：现在由调用方直接给出任务。

## 测试

```sh
cd backend/agents/taskagents && go test ./...
```

单元测试用脚本化的空间、Worker 和 Gate，不调用模型，覆盖：
- 任务类型不一致就拒绝，缺少必填参数就拒绝，没有 asker、asker 不在组装里也拒绝；
- 主控、群聊、总线三种协作方式下，同样的评测都能跑通；
- 现有知识能回答的直接回答、不派发，按版本问，问数工具交给 `Askers`；
- 语义层里有知识时，没问过它就回答会被拒绝；局面里的任务追踪不带 Worker 查到的东西；
- 派发数超过空闲数、用了没被授权的数据源、缺主体、范围、口径或要查什么，都被拒绝并说明原因；派出的题同时执行；
- 第 1 轮的题在派发时就登记给 Gate；第 2 轮等首次构建，失败了会重试，3 次都没放行就停止；
- 第 1 轮放弃的题会告诉 Gate；第 1 轮中途出错时，首轮还在等的题一次全部从 Gate 上拿掉；
- 第 2 轮读首次构建放行的版本，之后各轮读最新版本；别人正在做、或者已经领走的首次构建会被等到有结果；重试次数按 Gate 记下的尝试次数算；
- 最后一轮不问 Worker，Worker 出错也照样回答；
- 逐份验收，只退回那一份、退给原来的 Worker，验收通过才写入；
- 每题最多退回 2 次；
- 不符合 Node Contract 的工作直接退回，依据未授权数据源或者它的字典的工作也直接退回；授权数据源的字典可以作为依据；
- 成功读到语义层和问数额度都按尝试计，额度用完的尝试之后，重来的尝试还能问；上一次尝试留下的锁不影响下一次；
- `<decision>` 块里只能有一个对象；
- 最后一轮只能回答；
- 一直给不出合格决定就停止；
- 只在给出记忆时才继承；
- 知识工具：按版本读；各工具的内容，包括证据是否仍然有效、整条归并链上的证据；问数上限跨工具服务计数，同时问也不超额；成功读到的另记。

功能测试必须调用真模型，在临时测试底座里（`backend/testbed` 的 `TestE2ETaskAgents`）：
1. 从 DABstep 的一道题出发，Task Agents（群聊）派给临时的 Worker（带任务包查询工具的 Claude Code）；
2. 逐份验收后写入；
3. 真的 Knowledge Runner 在语义空间上做首次构建；
4. Task Agents 经 `host knowledge-tools` 问语义层作答，和标准答案比对。
