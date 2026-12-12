# runner

运行层：把 factory 组装出的 Unit 放到调度引擎上运行。模块里有两个包：

| 包 | 职责 |
|---|---|
| [`runner/orchestrator`](orchestrator/) | 通用调度引擎：并发、优先级、准入排队、重试、暂停、超时、触发器、跨任务、持久化；只依赖标准库，不认识 agent |
| `runner` | 把 Unit 接到引擎上 |

`runner` 包负责三件事：把任务路由到 Unit 的实例或协作上，把协作的每一轮变成引擎上的子任务，以及用准入插点实现 workspace 写权限互斥。

组装和运行分成两层：factory 只决定"这组 agent 是什么、怎么协作"，runner 决定"它们怎么被调度"。测试运行用临时引擎跑一次就扔；以后正式运行已发布的组装，用常驻引擎（带 Store、触发器）运行同样的 Unit。

## 用法

```go
u, _ := factory.Build(factory.Assembly{...}) // 见 factory
e, _ := runner.New(u, orchestrator.WithConcurrency(8), orchestrator.WithMaxAttempts(3))
e.Start(ctx)

// 协作：用户的输入交给 lead，agent 们互相发消息，直到 lead 回答用户。
id, _ := e.Submit(runner.Collaborate(orchestrator.Task{Input: []byte("...")}, "lead"))
snap, _ := e.Wait(ctx, id) // snap.Output 是 lead 的回答

// 单独运行一次某个实例，不参与协作。
id, _ = e.Submit(runner.Assign(orchestrator.Task{Input: []byte("...")}, "reviewer"))
```

`runner.New` 返回的就是 `*orchestrator.Engine`，引擎的全部能力都可以直接用。引擎的准入插点由 runner 占用（用来实现写权限互斥），在选项里传入的 `WithAdmission` 会被覆盖。

## 规则

- **路由**：`Assign` 指定任务在哪个实例上跑一次，名字记在 `Task.Meta["harness"]`（`runner.HarnessKey`）里；`Collaborate` 指定协作从哪个实例开始。两者都返回任务的副本，不改调用方的 `Meta`。
- **错误映射**：实例没登记（`harness.ErrNotFound`）或 harness 返回包了 `harness.ErrPermanent` 的错误时，任务直接失败，不重试，错误文本保持不变；其他错误按引擎的重试策略处理。
- **进度事件**：harness 上报的事件原样转发到引擎的事件流，挂在正在运行的那个任务上。
- **控制信号**：暂停、取消、超时通过 `ctx` 传给 harness。
- **写权限互斥**：一个任务要写的路径（`Unit.Files`）和某个正在运行的任务重叠时，它会**在队列里等待**，直到那个任务这次运行结束；读权限之间不冲突。排在前面、正在等待的任务要写的路径，后面的任务也不能抢先写，避免大范围写的任务被饿死。等待原因可以在 `Snapshot.Blocked` 里看到。多个任务给同一棵目录树划分不重叠的写范围，就能真正并行。数仓不参与写权限互斥：同时写同一个数仓不会让任务等待，并发由存储本身（SQLite 的锁和事务）处理。协作任务自己不访问任何东西，不占写权限。

## 协作

`Collaborate(task, entry)` 把一个任务变成一次协作（`Unit.Collaborate`），任务的输出就是入口实例给用户的回答。

- **轮次就是任务**：每一轮是协作任务的一个子任务（ID 由协作任务的 ID 推出），在该 agent 的实例上跑（`Unit.RunRound`），同样享有并发、重试和写权限互斥。
- **暂停和重启**：协作任务暂停后恢复、或者引擎带着 Store 重启后再次运行时，同样 ID 的轮次已经存在，直接接上，不会重跑。取消协作或超时，会取消正在进行的轮次；暂停和关闭引擎不取消。
- **失败**：协作以 `collaboration.ErrFailed` 失败（入口失败、超出轮次上限）或入口没登记时，任务直接失败，不重试，因为重跑会接上同样的轮次、得到同样的结果。
- **事件**：协作的 A2A 事件（`collaboration.EventA2A`）作为协作任务的事件发到引擎的事件流里；每一轮自己的事件（比如模型写出的文字）在对应的子任务上。

## 测试

```sh
go test -skip E2E ./...       # 引擎本身的语义，以及用假 harness 和假 workspace 验证路由、错误映射、写权限互斥和协作的调度
cp ../.env.example ../.env    # 在 backend/.env 里填好 base url、model、key
go test -run E2E -v .         # 真实的 Claude Code / Codex / pi 在本地 workspace 上经由组装后的引擎运行
```

端到端测试需要对应的 CLI（`claude`、`codex`、`pi`）在 PATH 里，并且 `backend/.env` 里对应的配置已经填好；缺哪个就跳过哪个。Claude Code 需要 Anthropic 兼容的接口，Codex 需要 OpenAI 兼容的接口（`CODEX_WIRE_API` 选 `responses` 或 `chat`）；pi 用 `PI_API` 指定接口协议。协作的端到端测试会验证：每个真实 agent 都能接着自己的会话继续；每个真实 agent 分别作为消息风格的 lead、群聊的主持人、总线的入口，都能按协作说明从另一个 agent 那里拿到信息，再用它回答用户。
