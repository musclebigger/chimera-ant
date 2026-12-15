# runner

运行层：运行 factory 组装出的 Unit 的协作，也就是负责真正把每一轮跑起来。collaboration 决定下一轮该谁、给它什么，runner 负责执行：

- **立即开跑**：协作启动一轮，这一轮就开一个 goroutine 去跑（`Unit.RunRound`）。
- **并发上限**：一次协作里最多同时运行几轮（`Options.Concurrency`，默认 4）。群聊、总线，或者一次给多个 agent 派活时，会有几轮同时跑。
- **写权限互斥**：一轮要写的路径（`Unit.Files`）和某个正在运行的轮次重叠时，它**等待**那一轮结束；读权限之间不冲突。轮次按启动的先后排队：排在前面、还在等待的轮次要写的路径，后面的轮次也不能抢先写，避免大范围写的轮次被饿死。多个 agent 给同一棵目录树划分不重叠的写范围，就能真正并行。数仓不参与写权限互斥，同时写同一个数仓由存储本身（SQLite 的锁和事务）处理。
- **取消和超时**：通过 `ctx` 传入。协作被取消或超时，正在跑的轮次一起停下，排队的轮次不再开跑，`Collaborate` 以 `ctx` 的原因失败；它等所有轮次都停下才返回，所以返回之后不会再有 agent 写东西。
- **不重试**：harness 自己会重试 API 出错这类临时故障，runner 不再整轮重跑。一轮失败就是失败，失败原因交给协作处理（比如回复给派活的 agent）。

## 用法

```go
u, _ := factory.Build(factory.Assembly{...}) // 见 factory

answer, err := runner.Collaborate(ctx, u, "c1", "lead", "用户的输入", runner.Options{Concurrency: 4}, func(ev runner.Event) {
    // ev.Round 为空是协作自己的事件，否则是这一轮的事件，ev.Agent 是跑这一轮的 agent
})
```

`id` 是协作的 ID，同一个 workspace 上同时进行的协作要各用各的：agent 的会话按它命名，保存在 workspace 的私有空间里。

## 事件

`emit` 按发生的先后，一次一条地收到协作的所有事件，每条带时间：

轮次的事件带着 `Round`（轮次 ID）和 `Agent`（跑这一轮的 agent），协作自己的事件两者都为空。

| `Round` | `Kind` | 含义 |
|---|---|---|
| 空 | `a2a.status`（`collaboration.EventA2A`） | 协作里的一条消息，`Data` 是 A2A 的 `TaskStatusUpdateEvent` |
| 轮次 ID | `blocked` | 这一轮要等写权限，`Data` 说明在等谁 |
| 轮次 ID | `state.running` | 这一轮开始运行 |
| 轮次 ID | harness 上报的事件：`text`、`tool`、`tool.result` 等 | 模型写出的文字、调用的工具和工具的结果（见 harness） |
| 轮次 ID | `state.succeeded` / `state.failed` / `state.cancelled` | 这一轮结束；一轮先报告结束，再让等它的轮次开跑 |

## 测试

```sh
go test -skip E2E ./...       # 用假 harness 和假 workspace 验证事件、失败不重试、取消、并发上限和写权限排队
cp ../.env.example ../.env    # 在 backend/.env 里填好 base url、model、key
go test -run E2E -v .         # 真实的 Claude Code / Codex / pi 在本地 workspace 上协作
```

端到端测试需要对应的 CLI（`claude`、`codex`、`pi`）在 PATH 里，并且 `backend/.env` 里对应的配置已经填好；缺哪个就跳过哪个。Claude Code 需要 Anthropic 兼容的接口，Codex 需要 OpenAI 兼容的接口（`CODEX_WIRE_API` 选 `responses` 或 `chat`）；pi 用 `PI_API` 指定接口协议。单独一个 agent 干活，就是只有它自己的协作。测试会验证：每个真实 agent 都能回答、遵守绑定的 system prompt、上报模型写出的文字、能被取消；pi 能在 workspace 里写文件、把数据存进数仓给别人读；几个都要写整个 workspace 的 agent 会轮流写；每个真实 agent 都能接着自己的会话继续；每个真实 agent 分别作为消息风格的 lead、群聊的主持人、总线的入口，都能按协作说明从另一个 agent 那里拿到信息，再用它回答用户。
