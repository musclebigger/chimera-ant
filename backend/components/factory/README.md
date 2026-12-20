# factory

组装层：把各个 component 组装成一个 **Unit**，它运行组装里的 agent 的协作。每次运行都在共享 workspace 上的独立执行环境里进行，并带上该实例绑定的 system prompt 和权限；实例之间按组装的协作风格**协作**（由 collaboration 组件驱动）。它是唯一知道所有 component 的地方，而且只通过统一接口 `harness.Harness` 使用 harness，不包含任何适配器代码。

factory 只管**组装**，不管**执行**：一轮什么时候跑、同时跑几轮、写权限冲突时谁等谁，都不在这里，Unit 被调用时就运行，不排队。这些是 [runner](../../agents/runner/) 的事。

## 用法

```go
reg := harness.NewRegistry()
reg.Register("lead", claudecode.Harness{...})
reg.Register("reviewer", codex.Harness{...})

lib, _ := prompt.Load(os.DirFS("data/prompts"))

u, _ := factory.Build(factory.Assembly{
    Workspace: local.Workspace{
        Root:  "/path/to/project",
        Homes: "/path/to/conversations", // 协作中各 agent 的会话保存在这里
    },
    Harnesses: reg,
    Prompts:   lib,
    Bind: map[string][]string{ // harness 实例名 → 按顺序拼接的片段
        "lead":     {"roles/lead", "rules/safety"},
        "reviewer": {"roles/reviewer", "rules/safety"},
    },
    Descriptions: map[string]string{ // harness 实例名 → 联系它的 agent 看到的介绍
        "reviewer": "审查代码改动，指出问题",
    },
    Policies: map[string]permission.Policy{ // harness 实例名 → 运行时能做什么
        "lead": {
            Files:    permission.Grants{{Path: ".", Access: permission.Read}, {Path: "src", Access: permission.Write}},
            Contacts: []string{"reviewer"},
        },
        "reviewer": {Files: permission.Grants{{Path: ".", Access: permission.Read}}},
    },
    Tools: map[string][]harness.Tool{ // harness 实例名 → 运行时额外能用的工具服务，比如任务包带来的查询接口
        "reviewer": {{Name: "taskenv", Command: "/path/to/taskenv", Args: []string{"/path/to/package"}}},
    },
    Style:     collaboration.Messages, // 协作风格；总线还要填 Topics
    MaxRounds: 30, // 一次协作里所有 agent 加起来最多运行 30 轮；0 表示 50
})

```

Unit 有三个方法：

| 方法 | 作用 |
|---|---|
| `Collaborate(ctx, id, rounds, emit, entry, 输入)` | 运行一次协作，每一轮交给传入的 `collaboration.Rounds` 去跑 |
| `RunRound(ctx, round, emit)` | 运行协作中的一轮（`collaboration.Round`），见下文 |
| `Files(名字)` | 实例在 workspace 里的访问范围，供执行方做写权限互斥 |

## 协作

协作本身（风格、结尾标签、协作说明、A2A 事件）在 [collaboration 组件](../collaboration/) 里，factory 只负责接线：

- **团队**：`Build` 用各实例策略里的 `Contacts`、`Descriptions`、`Style`、`Topics` 和 `MaxRounds` 组成 `collaboration.Team`，并校验它，不合法就让 `Build` 报错。
- **协作**：`Collaborate` 先确认入口实例已登记（没登记就返回包了 `harness.ErrNotFound` 的错误，一轮也不开始），再交给 `Team.Run`：用户的输入交给 `entry`，agent 们一起干活，直到 `entry` 回答用户，返回这个回答。协作失败时返回包了 `collaboration.ErrFailed` 的错误。
- **轮次怎么跑由调用方决定**：每一轮通过传入的 `Rounds` 启动和等待。调用方决定什么时候、和谁一起跑，再用 `RunRound` 真正运行；runner 就是这样的执行方。
- **轮次**：`RunRound` 在该轮 agent 的 harness 上运行，system prompt 依次是绑定的 prompt 和协作说明（`Team.Guide`）。
- **会话**：每段会话保存在 workspace 保留下来的私有空间里（`workspace.Setup.Home`，名字就是 `Round.Conversation`），第一轮用 `harness.Keep`，之后用 `harness.Continue`。所以做协作时 workspace 必须配置保存会话的地方（`local.Workspace.Homes`）。

## 组装规则

- **system prompt**：`Bind` 把片段按顺序拼好，绑定到 harness 实例上；在哪个实例上运行，就带上那个实例的 prompt（追加到 agent 内置 prompt 之后），后面是协作说明。没有绑定的实例不追加。prompt 在 `Build` 时一次拼好，绑定了不存在的片段会直接让 `Build` 报错；改了片段文件，需要重新 `Build` 才生效。
- **工具**：`Tools` 给实例配的工具服务，在该实例的每一轮都放进 `harness.Request.Tools`；没有配的实例不带工具。`Build` 校验每个实例的列表：名字合法（`harness.ValidToolName`）、不重名、`Command` 不为空，否则报错。harness 不支持工具时，那一轮返回它的永久失败。
- **workspace**：每次运行在 workspace 上打开一个只挂载授权路径的执行环境（只读授权挂成只读），交给 harness，运行结束后关闭。
- **权限**：实例的策略就是它的权限，不管是谁派的活；没有策略的实例看不到 workspace 的任何部分，也不能联系别人。`Files(名字)` 返回实例在 workspace 里的访问范围（清理过的路径），供执行方实现写权限互斥（见 [runner](../../agents/runner/)）；factory 自己不排队，同时调用几次就同时跑几次。
- **按名字解析的时机**：真正运行时才去注册表里查，所以 `Build` 之后再登记的 harness 也能用。
- **名字没登记**：返回包了 `harness.ErrNotFound` 的错误，错误信息里带上这个名字。
- **错误**：harness 返回的错误原样返回，要不要重试由调用方决定（包了 `harness.ErrPermanent` 表示重试也没用）。
- **进度事件**：harness 通过 `req.Emit` 上报的事件原样交给调用时传入的 `emit`；`emit` 为 nil 时丢弃。
- **控制信号**：取消、超时等都通过 `ctx` 传给 harness。

## 测试

```sh
go test ./...   # 用假 harness 和假 workspace 验证组装规则和协作的接线
```

真实 agent 的端到端测试在 [runner](../../agents/runner/)：Unit 总是经由 runner 运行，端到端测试也走这条路。
