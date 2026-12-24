# workers

Worker 运行组（蓝图对象 44，以及同类的 17、19）：一种 Production 运行组。每个运行组一次只做 Task Agents 派来的一题：用外部测试任务包（#37）的查询接口，在任务包配给的计算上执行查询，只带回结果；按 Node Contract 交回候选节点、证据引用（数据源、字段、位置、来源版本）、初始分类提案和不确定性，以及一份工作总结。验收通过后，由做这道题的运行组写入自己的 Work。它不需要了解整个知识库的结构。44、17、19 是同一种运行组的多个实例，实现为这一个模块。

`Groups` 实现 Task Agents 声明的接口 `taskagents.Workers`（`Idle`、`Do`、`Write`）。

空间由组件管理的工厂组装（`factory.Assembly`）：harness、提示词、协作方式、workspace，以及任务包的查询接口（MCP，放在 `Assembly.Tools` 里）。和 Task Agents 一样，这个包不看协作方式：每做一题，就用 `runner.Collaborate` 从入口实例开始跑一次协作，读入口交回的回答。对空间的要求只有一条：入口实例的回答末尾写 `<report>` 块，靠入口的提示词来教。格式也写在每题的输入里。

## 分工

- **agent 做判断**：查什么、怎么查、结果说明了什么、把握有多大。
- **代码管必须成立的事**：
  - 交回的结果必须是一个 `<report>` JSON 对象，不认识的字段直接拒绝；工作总结不能为空；
  - 候选节点符合 Node Contract，和写入时同一套规则（`production.Check`）：至少一个候选，每个是 fact、entity 或 claim，有陈述，至少依据一个字段，字段不重复，文档字段要写位置；
  - 字段只能依据这道题授权的数据源、这些数据源的字段字典，或者任务包的文档。文档按路径写，也认文档名（`taskpack.DocumentName`），但只在没有同名数据源时才认；写入的一律是路径，所以同一个文档字段不会以名字和路径各算一次；
  - 字段的来源类型和版本由代码按任务包填，不由模型写：数据源是 `database`，文档是 `document`，版本是任务包里这个文件的 SHA-256；
  - 一个运行组一次只做一题；不同的运行组同时做，互不等待；
  - 只写自己的 Work。

结果不合格时，把原因告诉运行组，让它重新交回，最多 3 次。3 次都不合格，这道题就以包着 `ErrNoReport` 的错误结束，不合格的结果不会交给验收。

```go
groups := &workers.Groups{
    Space: workers.Space{
        Assembly: a,         // 组装：Tools 里给入口实例接上任务包的查询接口
        Entry:    "worker",  // 交回 <report> 的实例
    },
    Names:   []string{"worker-1", "worker-2", "worker-3"}, // 运行组，每个一次一题
    Package: pkg,           // 任务包：数据源、文档和它们的指纹
    Work:    rt,            // Knowledge Runtime 的知识产出层（runtime.Runtime 实现 Writer）
}
e := &taskagents.Evaluation{Workers: groups /* … */}
```

## 一题怎么做

1. **领题**：`Do` 取一个空闲的运行组；被退回的题交回原来的运行组（`Assignment.Worker`），它正忙就等它空出来。两种等待都随 context 取消。`Idle` 是空闲的运行组数，Task Agents 据此决定派几题。
2. **输入**：题目（主体、范围、口径、要查什么）、能用的数据源（只列这道题授权的）、能读的文档（任务包的文档，加上授权数据源的字段字典，按路径列出），以及交回格式。被退回时，还带上每次退回的原因，以及上一次交回的结果：按交回格式给出，不含代码填的来源类型和版本，照抄也能通过校验。只补做这一份。每个运行组只记着自己上一次交回的结果，不随题目累积；它中间做过别的题，就不再带上。
3. **交回**：入口实例在回复末尾写 `<report>{"summary": …, "candidates": [{"id", "kind", "statement", "fields": [{"source", "name", "locator"}], "proposal", "uncertainty"}]}</report>`。代码校验通过后，交给 Task Agents 的就是 `taskagents.Report`：题、运行组、工作总结、候选节点。
4. **写入**：Task Agents 验收通过后调 `Write`。做这道题的运行组以自己的身份（`semantic.RoleWorker`）把 Work 写进 Knowledge Runtime 的知识产出层，每题一份 Work（`WorkID`）。报告不是这组运行组的，就拒绝；验收不是给这个运行组、这道题的，Knowledge Runtime 拒绝。所以一个运行组写不进别的运行组的 Work。

## 测试

```sh
cd backend/agents/workers && go test ./...
```

单元测试用脚本化的 agent，在真的组装上跑，写入真的 SQLite Knowledge Runtime，不调用模型，覆盖：
- 每题的输入：题目、只列授权的数据源、文档和字段字典、交回格式；任务包的查询接口作为工具交给运行组；
- 报告：工作总结和候选节点，字段按任务包填来源类型和版本；文档字段（按文档名或路径）是 `document`，写成路径，以名字和路径各写一次的被拒绝；和数据源同名的文档只认路径；
- 不合格的结果带着原因重来：没有 `<report>`、多了不认识的字段、合格的对象后面还有别的、工作总结为空、没有候选、类别不对、文档字段没写位置、依据了没授权的数据源；3 次都不合格就报错，不交给验收；
- 退回的题回到原来的运行组，带上原因和上一次交回的结果（按交回格式，照抄能通过）；运行组中间做过别的题就不带；运行组正忙时等它，一直等到 context 结束也不跑；记着的结果不超过运行组数；
- 只写自己的 Work：验收给了别的运行组、别的题，或者没有 Task Agents 的验收，或者报告不是这组运行组的，都写不进；
- 运行组同时做各自的题，都忙时新题等着；各自写入自己的 Work，先后不限。

功能测试必须调用真模型，在临时测试底座里：`backend/testbed` 的 Task Agents 功能测试（`TestE2ETaskAgents`、`TestE2ETaskAgentsHandBack`）用这个模块做 Worker，产出经真的 Knowledge Runtime 落库，由 Knowledge Runner 的首次构建读到。
