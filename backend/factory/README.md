# factory

组装层：把各层组装成一套能跑的编排。任务由编排层调度，在注册表里的 harness 实例上运行；每次运行都在共享 workspace 上的独立执行环境里进行，并带上该实例绑定的 system prompt、数仓和权限。实例之间的**协作**由 collaboration 组件驱动，factory 负责把它的每一轮接到编排层的任务上（见下文）。它是唯一知道所有层的地方，而且只通过统一接口 `harness.Harness` 使用 harness，不包含任何适配器代码。

## 用法

```go
reg := harness.NewRegistry()
reg.Register("lead", claudecode.Harness{...})
reg.Register("reviewer", codex.Harness{...})

lib, _ := prompt.Load(os.DirFS("data/prompts"))

e, _ := factory.New(factory.Assembly{
    Workspace: local.Workspace{
        Root:  "/path/to/project",
        Trees: map[string]string{factory.WarehouseTree: "/path/to/warehouses"},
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
    Warehouses: map[string]string{ // harness 实例名 → 它自己的数仓
        "lead":     "lead-wh",
        "reviewer": "reviewer-wh",
    },
    Policies: map[string]permission.Policy{ // harness 实例名 → 运行时能做什么
        "lead": {
            Files:      permission.Grants{{Path: ".", Access: permission.Read}, {Path: "src", Access: permission.Write}},
            Warehouses: permission.Grants{{Path: "reviewer-wh", Access: permission.Read}},
            Contacts:   []string{"reviewer"},
        },
        "reviewer": {Files: permission.Grants{{Path: ".", Access: permission.Read}}},
    },
    Style:     collaboration.Messages, // 协作风格；总线还要填 Topics
    MaxRounds: 30, // 一次协作里所有 agent 加起来最多运行 30 轮；0 表示 50
}, orchestrator.WithConcurrency(8), orchestrator.WithMaxAttempts(3))
e.Start(ctx)

// 协作：用户的输入交给 lead，agent 们互相发消息，直到 lead 回答用户。
id, _ := e.Submit(factory.Collaborate(orchestrator.Task{Input: []byte("...")}, "lead"))
snap, _ := e.Wait(ctx, id) // snap.Output 是 lead 的回答

// 单独运行一次某个实例，不参与协作。
id, _ = e.Submit(factory.Assign(orchestrator.Task{Input: []byte("...")}, "reviewer"))
```

`factory.New` 返回的就是 `*orchestrator.Engine`，编排层的全部能力（并发、重试、暂停、超时、触发器、持久化）都可以直接用。引擎的准入插点由 factory 占用（用来实现写权限互斥），在选项里传入的 `WithAdmission` 会被覆盖。

## 协作

`Collaborate(task, entry)` 把一个任务变成一次协作：任务的输入作为用户的消息交给 `entry`，agent 们按组装的协作风格一起干活，直到 `entry` 回答用户，任务的输出就是这个回答。协作本身（风格、结尾标签、协作说明、A2A 事件）在 [collaboration 组件](../components/collaboration/) 里，factory 只负责接线：

- **团队**：`New` 用各实例策略里的 `Contacts`、`Descriptions`、`Style`、`Topics` 和 `MaxRounds` 组成 `collaboration.Team`，并校验它，不合法就让 `New` 报错。
- **轮次就是任务**：每一轮是协作任务的一个子任务（ID 由协作任务的 ID 推出），在该 agent 的 harness 上跑，同样享有并发、重试和写权限互斥。轮次的 system prompt 依次是绑定的 prompt、数仓说明和协作说明（`Team.Guide`）。
- **会话**：每段会话保存在 workspace 保留下来的私有空间里（`workspace.Setup.Home`，名字就是 `Round.Conversation`），第一轮用 `harness.Keep`，之后用 `harness.Continue`。所以做协作时 workspace 必须配置保存会话的地方（`local.Workspace.Homes`）。
- **暂停和重启**：协作任务暂停后恢复、或者引擎带着 Store 重启后再次运行时，同样 ID 的轮次已经存在，直接接上，不会重跑。取消协作或超时，会取消正在进行的轮次；暂停和关闭引擎不取消。
- **失败**：协作以 `collaboration.ErrFailed` 失败（入口失败、超出轮次上限）时，任务直接失败，不重试，因为重跑会接上同样的轮次、得到同样的结果。
- **事件**：协作的 A2A 事件（`collaboration.EventA2A`）作为协作任务的事件发到编排层的事件流里；每一轮自己的事件（比如模型写出的文字）在对应的子任务上。

## 组装规则

- **路由**：`Assign` 指定任务在哪个 harness 上跑一次，名字记在 `Task.Meta["harness"]` 里；`Collaborate` 指定协作从哪个实例开始。
- **system prompt**：`Bind` 把片段按顺序拼好，绑定到 harness 实例上；任务在哪个实例上跑，就带上那个实例的 prompt（追加到 agent 内置 prompt 之后），后面依次是数仓说明和（协作中的轮次才有的）协作说明。没有绑定的实例不追加。prompt 在 `New` 时一次拼好，绑定了不存在的片段会直接让 `New` 报错；改了片段文件，需要重建引擎才生效。
- **workspace**：每次运行在 workspace 上打开一个只挂载授权路径的执行环境（只读授权挂成只读），交给 harness，运行结束后关闭。
- **数仓**：数仓是 agent 自己的数据空间，是 workspace 里 `WarehouseTree` 这棵树下的一个目录，agent 在里面自由建库，内容跨运行保留。`Warehouses` 给实例绑定它自己的数仓：名字必须是单独一段路径，实例对它有完整的读写权限。别人的数仓要靠策略里的 `Warehouses` 授权，授权 `.`（所有数仓）会让 `New` 报错。运行时，能访问的数仓都挂进执行环境（只读授权挂成只读），并通过 `harness.Request.Dirs` 告诉 harness 它们在哪里，好让带沙箱的 agent 能访问；同时在 system prompt 里追加一段说明：每个数仓的位置、哪个是它自己的、能不能写，以及共用时的约定（维护 README、SQLite 不用 WAL、设置 busy timeout）。有数仓的组装，workspace 必须配置 `WarehouseTree` 这棵树，否则运行时打开执行环境会失败。
- **权限**：实例的策略就是它的权限，不管是谁派的活；没有策略的实例看不到 workspace 的任何部分和别人的数仓，也不能联系别人。写权限互斥通过编排层的准入插点实现：一个任务要写的路径和某个正在运行的任务重叠时，它会**在队列里等待**，直到那个任务这次运行结束；读权限之间不冲突。排在前面、正在等待的任务要写的路径，后面的任务也不能抢先写，避免大范围写的任务被饿死。等待原因可以在 `Snapshot.Blocked` 里看到。多个任务给同一棵目录树划分不重叠的写范围，就能真正并行。数仓不参与写权限互斥：同时写同一个数仓不会让任务等待，并发由存储本身（SQLite 的锁和事务）处理。协作任务自己不访问任何东西，不占写权限。
- **按名字解析的时机**：任务真正开始运行时才去注册表里查，所以引擎建好之后再登记的 harness 也能用。
- **名字没登记**：任务直接失败，不重试，错误信息里带上这个名字。
- **错误映射**：harness 返回的普通错误会按编排层的策略重试；包了 `harness.ErrPermanent` 的错误被当作永久失败，错误文本保持不变。
- **进度事件**：harness 通过 `req.Emit` 上报的事件会原样转发到编排层的事件流。
- **控制信号**：暂停、取消、超时通过 `ctx` 传给 harness。

## 测试

```sh
go test -skip E2E ./...       # 用假 harness 和假 workspace 验证组装规则和协作的接线
cp ../.env.example ../.env    # 在 backend/.env 里填好 base url、model、key
go test -run E2E -v .         # 真实的 Claude Code / Codex / pi 在本地 workspace 上经由组装后的引擎运行
```

端到端测试需要对应的 CLI（`claude`、`codex`、`pi`）在 PATH 里，并且 `backend/.env` 里对应的配置已经填好；缺哪个就跳过哪个。Claude Code 需要 Anthropic 兼容的接口，Codex 需要 OpenAI 兼容的接口（`CODEX_WIRE_API` 选 `responses` 或 `chat`）；pi 用 `PI_API` 指定接口协议。协作的端到端测试会验证：每个真实 agent 都能接着自己的会话继续；每个真实 agent 分别作为消息风格的 lead、群聊的主持人、总线的入口，都能按协作说明从另一个 agent 那里拿到信息，再用它回答用户。
