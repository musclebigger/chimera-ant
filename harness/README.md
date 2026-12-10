# harness

harness 的管理层：定义所有 harness 都要实现的统一接口，存放各种 harness 的适配器，并提供一个按名字登记和取用 harness 实例的注册表。只依赖 Go 标准库，不知道编排层的存在。

## 统一接口

```go
type Harness interface {
    Run(ctx context.Context, req Request) (Response, error)
}
```

- `req.Input`：输入，比如 prompt。
- `req.Emit(kind, data)`：上报进度。没有人监听时什么也不做。
- 返回 `error` 表示这次运行失败；用 `%w` 包上 `ErrPermanent`，表示重试也没用。
- `ctx` 结束后必须尽快返回。

## 委派

`req.Delegator` 让一个 harness 把活交给其他已注册的 harness，这是"一个 agent 指挥其他 agent"的基础：

```go
id, err := req.Delegator.Delegate("codex", input) // 交出去，立即返回
resp, err := req.Delegator.Await(ctx, id)          // 等结果
req.Delegator.Cancel(id)                           // 不要了
```

harness 只知道"交给名叫 X 的 harness"，不知道委派出去的活怎么执行，那是调用方的事。单独调用 harness 时 `Delegator` 是 nil，表示不支持委派。

## 注册表

注册表里登记的是**实例**，也就是配置好、可以直接用的 harness。同一种 harness 可以配出多个实例，用不同的名字登记。

```go
reg := harness.NewRegistry()
reg.Register("claude-sonnet", claudecode.Harness{BaseURL: ..., Model: ..., APIKey: ...})
reg.Register("codex", codex.Harness{BaseURL: ..., Model: ..., APIKey: ...})

h, ok := reg.Get("codex")
reg.Names() // ["claude-sonnet", "codex"]
```

## 已有的 harness

| 包 | 说明 |
|---|---|
| `harness/claudecode` | Claude Code CLI（`claude -p`），对接 Anthropic 兼容的接口 |
| `harness/codex` | Codex CLI（`codex exec`），对接 OpenAI 兼容的接口；不读用户自己的 Codex 配置 |
| `harness/pi` | pi coding agent（`pi -p --mode json`），`API` 字段选接口协议（OpenAI / Anthropic / Google）；每次运行用独立的临时配置目录，不读写用户自己的 pi 配置，key 只通过环境变量传入、不落盘 |

这些适配器都通过 stdin 传 prompt。`ctx` 取消时会杀掉整个进程树，包括 Windows 上 npm shim 拉起的 node 子进程。

## 新增一种 harness

1. 新建子包 `harness/<名字>/`，实现 `harness.Harness`；
2. 如果是命令行工具，可以复用 `harness/internal/cli` 里的子进程执行逻辑；
3. 用的时候配好实例，登记到注册表。

factory 和编排层都不需要改。

## 目录

```
harness.go      统一接口
registry.go     实例注册表
claudecode/     Claude Code 适配器
codex/          Codex 适配器
pi/             pi 适配器
internal/cli/   命令行类适配器共用的子进程执行逻辑，外部无法 import
```
