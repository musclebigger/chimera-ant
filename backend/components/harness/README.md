# harness

harness 的管理层：定义所有 harness 都要实现的统一接口，存放各种 harness 的适配器，并提供一个按名字登记和取用 harness 实例的注册表。只依赖 Go 标准库，不知道编排层、workspace 和权限的存在。

## 统一接口

```go
type Harness interface {
    Run(ctx context.Context, req Request) (Response, error)
}
```

- `req.Input`：输入，比如 prompt。
- `req.SystemPrompt`：追加到 agent 内置 system prompt 后面的内容，内置的那部分保留。为空表示不追加。
- `req.Env`：这次运行的执行环境，必填。harness 只能通过它启动进程（`Run`）、读写自己的私有文件（`WriteFile` / `ReadFile` / `Path`），不直接碰宿主机。没有它时返回 `ErrNoEnv`，属于永久失败。
- `req.Dirs`：工作目录之外、这次运行可以使用的目录（比如数仓），路径是命令在执行环境里看到的位置，`Write` 表示可写。agent 自己会把访问范围限制在工作目录里的，适配器负责把这些目录登记给它：Claude Code 每个目录都加 `--add-dir`；Codex 只给可写目录加 `--add-dir`，因为它的沙箱本来就能读任何地方；pi 没有自己的沙箱，不需要处理。
- `req.Emit(kind, data)`：上报进度。没有人监听时什么也不做。适配器把模型写出的文字（每条 assistant 消息）以 `harness.EventText`（`"text"`）事件实时上报，不上报 CLI 的原始输出。
- 返回 `error` 表示这次运行失败；用 `%w` 包上 `ErrPermanent`，表示重试也没用。
- `ctx` 结束后必须尽快返回。

## 委派

`req.Delegator` 让一个 harness 把活交给其他已注册的 harness，这是"一个 agent 指挥其他 agent"的基础：

```go
id, err := req.Delegator.Delegate("codex", input)  // 交出去，立即返回；带上自己的全部文件权限
id, err := req.Delegator.Delegate("codex", input,  // 只交出一部分权限
    harness.FileAccess{Path: "src/auth", Write: true})
resp, err := req.Delegator.Await(ctx, id)           // 等结果
req.Delegator.Cancel(id)                            // 不要了
```

harness 只知道"交给名叫 X 的 harness"，不知道委派出去的活怎么执行、允不允许，那是调用方的事；不允许时 `Delegate` 返回错误。只能等待和取消自己委派出去的活。单独调用 harness 时 `Delegator` 是 nil，表示不支持委派。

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
| `harness/claudecode` | Claude Code CLI（`claude -p`），对接 Anthropic 兼容的接口；system prompt 通过 `--append-system-prompt-file` 追加 |
| `harness/codex` | Codex CLI（`codex exec`），对接 OpenAI 兼容的接口；`CODEX_HOME` 放在执行环境的私有空间里，不读写用户自己的 Codex 配置；system prompt 作为 `developer_instructions` 追加；`Sandbox` 字段选 Codex 自带沙箱的模式，默认只读，要让它写文件需改成 `workspace-write` |
| `harness/pi` | pi coding agent（`pi -p --mode json`），`API` 字段选接口协议（OpenAI / Anthropic / Google）；配置目录放在执行环境的私有空间里，不读写用户自己的 pi 配置，key 只通过环境变量传入、不落盘；system prompt 通过 `--append-system-prompt` 追加 |

这些适配器都通过 stdin 传 prompt，system prompt 则写进执行环境的私有文件再交给 CLI，多行文本不会被 Windows 的 `.cmd` shim 转义坏。`ctx` 取消时会杀掉整个进程树，包括 Windows 上 npm shim 拉起的 node 子进程。

## 新增一种 harness

1. 新建子包 `harness/<名字>/`，实现 `harness.Harness`；
2. 只通过 `req.Env` 启动进程和读写文件；
3. 用的时候配好实例，登记到注册表。

factory 和编排层都不需要改。

## 目录

```
harness.go      统一接口
registry.go     实例注册表
claudecode/     Claude Code 适配器
codex/          Codex 适配器
pi/             pi 适配器
internal/excerpt/  截取命令输出用于错误信息，外部无法 import
```
