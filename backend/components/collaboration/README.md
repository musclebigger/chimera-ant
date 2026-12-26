# collaboration

协作层：让一组 agent 一起完成用户的任务。用户的输入交给一个 agent（入口），agent 们按团队的协作风格一轮一轮地配合，直到入口回答用户。只依赖 A2A 官方 Go SDK（`github.com/a2aproject/a2a-go/v2`，只用它的数据模型），不知道编排、harness、workspace 和权限的存在。

## 模型

agent 是一个黑盒，一次跑一**轮**：拿到一段输入，干活，在最终回复的结尾用标签说明这一轮的结果。只有标签是固定的，标签里写什么由 agent 自己决定，标签上多余的属性会被忽略；用了标签之后，标签外的文字不会被转交；没有任何标签的回复整个当作完成。看起来像标签、却没按格式写的（比如 `<publish topic=x>` 少了引号），不会被悄悄当成"没有标签"，而是让这一轮作废、要求重写。

每条消息都是一个 **A2A 任务**（用户和 agent 之间，或者两个 agent 之间），有 working、input-required、completed、failed 几种状态，每次变化都报告成一个 A2A 事件。

一轮具体怎么跑（用哪个 harness、在哪个环境、有什么权限）由调用方通过 `Rounds` 接口决定。本包只决定每一轮拿到什么输入，以及根据回复接下来发生什么。

## 用法

```go
team := collaboration.Team{
    Style:        collaboration.Messages,
    Contacts:     map[string][]string{"lead": {"writer", "reviewer"}},
    Descriptions: map[string]string{"writer": "写初稿和修改稿"},
    MaxRounds:    30, // 0 表示 50
}
if err := team.Validate(); err != nil { ... }

answer, err := team.Run(ctx, "collab-1", rounds, emit, "lead", "写一篇发布说明")
// errors.Is(err, collaboration.ErrFailed)：协作失败，重跑也不会变
// 其他错误：ctx 结束的原因

prompt := team.Guide("writer", "lead") // 每一轮都追加到 agent 的 system prompt 里
```

```go
type Rounds interface {
    Start(r Round) error                                  // 开始一轮；同一个 ID 已经开始过就接上
    Wait(ctx context.Context, id string) (Result, error)  // 等这一轮结束
    Cancel(id string)                                     // 取消
    Resumable(cause error) bool                           // 协作因为 cause 中断后还会再跑吗
}

type Round struct {
    ID           string // 由协作的 ID 推出，重跑时不变
    Agent        string
    Input        string
    Conversation string // 这一轮接着的会话名：单独一段路径，在任何文件系统上都安全
    Continue     bool   // 这段会话之前有成功的轮次，可以续接；false 表示开始
    Entry        string // 协作的入口，决定 agent 在协作里的角色（见 Guide）
}
```

## 风格

| 风格 | 怎么协作 | agent 能用的结尾 |
|---|---|---|
| `Messages` | 给联系人派活、回答它们的追问、转交任务；结果交还给派活的一方，派出去的活全部有回复后一起交给它 | 完成、`<ask>`、一个或多个 `<send to="名字">`、`<handoff to="名字">` |
| `Handoffs` | 同上，但只能转交、不能派活，同一时刻只有一个 agent 在干活 | 完成、`<ask>`、`<handoff>` |
| `GroupChat` | 所有 agent 共享一段对话，入口是主持人，每轮用 `<next>` 把发言权交给它的一个联系人；成员听到自己上次发言以来大家说的话（用户的请求是 `<request>`，别人的发言是 `<message from=…>`），回复就是它的发言 | 主持人：完成（回答用户）、`<ask>`、`<next to="名字">`；成员：纯文本 |
| `Bus` | agent 往话题上发布，订阅者被唤醒，收到 `<event topic=… from=…>`。按**波次**推进：一波里被唤醒的 agent 同时运行，这一波发布的内容等整波结束后按发布者排序投递，所以结果不取决于谁先跑完；发布者收不到自己发布的内容；一波什么都没投递出去时，入口收到 `<idle>` 来收尾 | 入口：完成（回答用户）、`<ask>`、一个或多个 `<publish topic="话题">`；其他：完成、`<publish>` |

总线投递的事件由 `Event` 写出（`Event.String`），不调用模型的实例（比如把收到的请求交给别处的入口）用 `Events` 把收到的输入读回成一条条事件，不用自己解析格式。

`Messages` 风格里 agent 收到的消息：别人派的活是 `<message from="名字">`，转交来的是 `<handoff from="名字">`，回复是 `<reply from="名字" status="completed|input-required|failed">`；用户的消息原样交给入口。

## 规则

- **会话**：消息风格里，同一个 agent 为同一个派活方干的活接着同一段会话（比如被打回修改时记得自己的初稿），为不同派活方干活的会话互相独立；群聊和总线里每个 agent 一段会话。会话保存在哪里由调用方根据 `Round.Conversation` 决定。
- **作废的回复**：标签写错（包括没按格式写、看起来像标签的文字）、用了当前风格或角色不允许的结尾、联系了联系人以外的 agent、给自己发消息、一次给同一个 agent 发两条、对方还在做你上次派的活时又给它发消息、把任务转交回派活的一方、发布到不存在或不允许发布的话题、总线上发布的内容里有一行以事件头（`<event topic=… from=…>`）开头（订阅者会把它当成另一条事件），这一轮都作废：agent 收到 `<error>…</error>` 说明原因，再跑一轮。
- **失败**：一轮失败，作为失败的回复交给等它的一方，由对方决定怎么办；入口失败，协作就以 `ErrFailed` 失败。
- **轮次上限**：一次协作里所有 agent 加起来最多跑 `MaxRounds` 轮（默认 50），超过就以 `ErrFailed` 失败，错误同时包着 `ErrOutOfRounds`，调用方据此区分"轮数用完"和别的失败。
- **中断和重跑**：`ctx` 结束时，正在跑的轮次会被取消，除非 `Rounds.Resumable` 认为这次中断之后协作还会再跑。轮次 ID 是确定的，用同一个 ID 重跑协作会接上已经开始的轮次、不会重跑它们，已经发生的消息会再报告一遍，消息 ID 不变。
- **事件**：`EventA2A`（`"a2a.status"`）事件的数据是 A2A 的 `TaskStatusUpdateEvent` JSON：上下文是协作的 ID，状态消息是带来这次变化的那条消息，`metadata` 里的 `from` 和 `to` 是发送方和接收方（`""` 表示用户），总线上还有 `topic`。
- **校验**：`Validate` 拒绝不存在的风格、负的轮次上限、非总线却有话题、话题没有名字或没有发布者、订阅者。更细的结构规则（比如联系人构成一棵树）是使用方的事。

## 测试

```sh
go test ./...
```

测试用一个按脚本回复的假 `Rounds`，不需要调度引擎和真实的 agent。

## 目录

```
collaboration.go  Team、Rounds、Run，以及所有风格共用的部分：轮次、会话、预算、事件
messaging.go      Messages 和 Handoffs 风格
groupchat.go      GroupChat 风格
bus.go            Bus 风格
guide.go          给 agent 的协作说明（Team.Guide）
reply.go          回复结尾的解析
```
