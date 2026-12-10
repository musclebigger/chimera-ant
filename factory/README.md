# factory

组装层：把 harness 注册表里的实例接到编排层上，组装出一个能跑的引擎。它是唯一同时依赖 `harness` 和 `orchestrator` 的地方，而且只通过统一接口 `harness.Harness` 使用 harness，不包含任何适配器代码。

## 用法

```go
reg := harness.NewRegistry()
reg.Register("claude-code", claudecode.Harness{...})
reg.Register("codex", codex.Harness{...})

e, _ := factory.New(reg, orchestrator.WithConcurrency(8), orchestrator.WithMaxAttempts(3))
e.Start(ctx)

id, _ := e.Submit(factory.Assign(orchestrator.Task{Input: []byte("...")}, "codex"))
snap, _ := e.Wait(ctx, id)
```

`factory.New` 返回的就是 `*orchestrator.Engine`，编排层的全部能力（并发、重试、暂停、超时、触发器、持久化）都可以直接用。

## 组装规则

- **路由**：每个任务用 `Assign` 指定要在哪个 harness 上跑，名字记在 `Task.Meta["harness"]` 里。
- **按名字解析的时机**：任务真正开始运行时才去注册表里查，所以引擎建好之后再登记的 harness 也能用。
- **名字没登记**：任务直接失败，不重试，错误信息里带上这个名字。
- **错误映射**：harness 返回的普通错误会按编排层的策略重试；包了 `harness.ErrPermanent` 的错误被当作永久失败，错误文本保持不变。
- **进度事件**：harness 通过 `req.Emit` 上报的事件会原样转发到编排层的事件流。
- **控制信号**：暂停、取消、超时通过 `ctx` 传给 harness。
- **委派**：harness 通过 `req.Delegator` 委派出去的活，在编排层里是委派方任务的子任务（`Parent` 指向委派方），同样享有并发、重试、超时、暂停和持久化。委派给没登记的名字会立即返回 `harness.ErrNotFound`，不会创建子任务。委派方在 `Await` 时会把并发名额让给子任务，所以层层委派也不会因为名额不够而卡死。

## 测试

```sh
go test -skip E2E ./...       # 用假 harness 验证组装规则
cp .env.example .env          # 填好 base url、model、key
go test -run E2E -v .         # 真实的 Claude Code / Codex / pi 经由组装后的引擎运行
```

端到端测试需要对应的 CLI（`claude`、`codex`、`pi`）在 PATH 里，并且 `.env` 里对应的配置已经填好；缺哪个就跳过哪个。Claude Code 需要 Anthropic 兼容的接口，Codex 需要 OpenAI 兼容的接口（`CODEX_WIRE_API` 选 `responses` 或 `chat`）；pi 用 `PI_API` 指定接口协议。
