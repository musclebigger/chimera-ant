# factory

组装层：把各层组装成一套能跑的编排。任务由编排层调度，在注册表里的 harness 实例上运行；每次运行都在共享 workspace 上的独立执行环境里进行，并带上该实例绑定的 system prompt、数仓和权限。它是唯一知道所有层的地方，而且只通过统一接口 `harness.Harness` 使用 harness，不包含任何适配器代码。

## 用法

```go
reg := harness.NewRegistry()
reg.Register("claude-code", claudecode.Harness{...})
reg.Register("codex", codex.Harness{...})

lib, _ := prompt.Load(os.DirFS("data/prompts"))

e, _ := factory.New(factory.Assembly{
    Workspace: local.Workspace{
        Root:  "/path/to/project",
        Trees: map[string]string{factory.WarehouseTree: "/path/to/warehouses"},
    },
    Harnesses: reg,
    Prompts:   lib,
    Bind: map[string][]string{ // harness 实例名 → 按顺序拼接的片段
        "codex":       {"roles/reviewer", "rules/safety"},
        "claude-code": {"roles/writer", "rules/safety"},
    },
    Warehouses: map[string]string{ // harness 实例名 → 它自己的数仓
        "claude-code": "writer-wh",
        "codex":       "reviewer-wh",
    },
    Policies: map[string]permission.Policy{ // harness 实例名 → 运行时能做什么
        "claude-code": {
            Files:      permission.Grants{{Path: ".", Access: permission.Read}, {Path: "src", Access: permission.Write}},
            Warehouses: permission.Grants{{Path: "reviewer-wh", Access: permission.Read}},
            DelegateTo: []string{"codex"},
        },
        "codex": {Files: permission.Grants{{Path: ".", Access: permission.Read}}},
    },
}, orchestrator.WithConcurrency(8), orchestrator.WithMaxAttempts(3))
e.Start(ctx)

id, _ := e.Submit(factory.Assign(orchestrator.Task{Input: []byte("...")}, "codex"))
snap, _ := e.Wait(ctx, id)
```

`factory.New` 返回的就是 `*orchestrator.Engine`，编排层的全部能力（并发、重试、暂停、超时、触发器、持久化）都可以直接用。引擎的准入插点由 factory 占用（用来实现写权限互斥），在选项里传入的 `WithAdmission` 会被覆盖。

## 组装规则

- **路由**：每个任务用 `Assign` 指定要在哪个 harness 上跑，名字记在 `Task.Meta["harness"]` 里。
- **system prompt**：`Bind` 把片段按顺序拼好，绑定到 harness 实例上；任务在哪个实例上跑，就带上那个实例的 prompt（追加到 agent 内置 prompt 之后），委派出去的子任务也一样。没有绑定的实例不追加。prompt 在 `New` 时一次拼好，绑定了不存在的片段会直接让 `New` 报错；改了片段文件，需要重建引擎才生效。
- **workspace**：每次运行在 workspace 上打开一个只挂载授权路径的执行环境（只读授权挂成只读），交给 harness，运行结束后关闭。
- **数仓**：数仓是 agent 自己的数据空间，是 workspace 里 `WarehouseTree` 这棵树下的一个目录，agent 在里面自由建库，内容跨运行保留。`Warehouses` 给实例绑定它自己的数仓：名字必须是单独一段路径，实例对它有完整的读写权限。别人的数仓要靠策略里的 `Warehouses` 授权，授权 `.`（所有数仓）会让 `New` 报错。运行时，能访问的数仓都挂进执行环境（只读授权挂成只读），并通过 `harness.Request.Dirs` 告诉 harness 它们在哪里，好让带沙箱的 agent 能访问；同时在 system prompt 末尾追加一段说明：每个数仓的位置、哪个是它自己的、能不能写，以及共用时的约定（维护 README、SQLite 不用 WAL、设置 busy timeout）。有数仓的组装，workspace 必须配置 `WarehouseTree` 这棵树，否则运行时打开执行环境会失败。
- **权限**：实例的策略是它权限的上限；没有策略的实例看不到 workspace 的任何部分和别人的数仓，也不能委派。被委派的任务，实际权限 = 它自己实例的策略 ∩ 委派方交下来的范围。数仓也一样：委派方把自己能访问的数仓（包括它自己的）整个交下去，子任务对别人数仓的权限取交集；但子任务**自己的数仓不衰减**，因为它属于实例的身份，不管谁来委派都跟着它。写权限互斥通过编排层的准入插点实现：一个任务要写的路径和某个正在运行、且与它无关的任务重叠时，它会**在队列里等待**，直到那个任务这次运行结束；读权限之间不冲突，子任务在祖先的写范围内写也不算冲突。排在前面、正在等待的任务要写的路径，后面的任务也不能抢先写，避免大范围写的任务被饿死。等待原因可以在 `Snapshot.Blocked` 里看到；如果等待形成循环，编排层会让其中一个任务以死锁失败。多个任务给同一棵目录树划分不重叠的写范围，就能真正并行。数仓不参与写权限互斥：同时写同一个数仓不会让任务等待，并发由存储本身（SQLite 的锁和事务）处理。
- **按名字解析的时机**：任务真正开始运行时才去注册表里查，所以引擎建好之后再登记的 harness 也能用。
- **名字没登记**：任务直接失败，不重试，错误信息里带上这个名字。
- **错误映射**：harness 返回的普通错误会按编排层的策略重试；包了 `harness.ErrPermanent` 的错误被当作永久失败，错误文本保持不变。
- **进度事件**：harness 通过 `req.Emit` 上报的事件会原样转发到编排层的事件流。
- **控制信号**：暂停、取消、超时通过 `ctx` 传给 harness。
- **委派**：harness 通过 `req.Delegator` 委派出去的活，在编排层里是委派方任务的子任务（`Parent` 指向委派方），同样享有并发、重试、超时、暂停和持久化。委派前依次检查：目标是否已登记（否则 `harness.ErrNotFound`）、委派方策略是否允许委派给它、是否超过子任务数和深度上限（否则 `permission.ErrDenied`）、交出去的权限是否超出委派方自己的（否则 `permission.ErrDenied`）；任何一项不通过都不会创建子任务。和别的任务写冲突不算拒绝，子任务照常创建，在队列里等待。委派出去的权限范围和祖先链记在任务的 `Meta` 里，随任务持久化。只能等待和取消自己委派出去的任务。委派方在 `Await` 时会把并发名额让给子任务，所以层层委派也不会因为名额不够而卡死。

## 测试

```sh
go test -skip E2E ./...       # 用假 harness 和假 workspace 验证组装规则
cp ../.env.example ../.env    # 在 backend/.env 里填好 base url、model、key
go test -run E2E -v .         # 真实的 Claude Code / Codex / pi 在本地 workspace 上经由组装后的引擎运行
```

端到端测试需要对应的 CLI（`claude`、`codex`、`pi`）在 PATH 里，并且 `backend/.env` 里对应的配置已经填好；缺哪个就跳过哪个。Claude Code 需要 Anthropic 兼容的接口，Codex 需要 OpenAI 兼容的接口（`CODEX_WIRE_API` 选 `responses` 或 `chat`）；pi 用 `PI_API` 指定接口协议。
