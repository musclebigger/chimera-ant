# harness

harness 的管理层：定义所有 harness 都要实现的统一接口，存放各种 harness 的适配器，并提供一个按名字登记和取用 harness 实例的注册表。只依赖 Go 标准库，不知道调度、workspace 和权限的存在。

## 统一接口

```go
type Harness interface {
    Run(ctx context.Context, req Request) (Response, error)
}
```

- `req.Input`：输入，比如 prompt。
- `req.SystemPrompt`：追加到 agent 内置 system prompt 后面的内容，内置的那部分保留。为空表示不追加。
- `req.Env`：这次运行的执行环境，必填。harness 只能通过它启动进程（`Run`）、读写自己的私有文件（`WriteFile` / `ReadFile` / `Path`），不直接碰宿主机。没有它时返回 `ErrNoEnv`，属于永久失败。
- `req.Dirs`：工作目录之外、这次运行可以使用的目录，路径是命令在执行环境里看到的位置，`Write` 表示可写。agent 自己会把访问范围限制在工作目录里的，适配器负责把这些目录登记给它：Claude Code 每个目录都加 `--add-dir`；Codex 只把可写目录写进配置的 `sandbox_workspace_write.writable_roots`，因为它的沙箱本来就能读任何地方（`codex exec resume` 不接受 `--add-dir`，所以统一写在配置里）；pi 没有自己的沙箱，不需要处理。
- `req.Tools`：agent 自带工具之外、这次运行还能用的工具，每项是一个通过 stdio 说 MCP 的工具服务：`Name`（只能用 ASCII 字母、数字、`-`、`_`，同一次运行里不能重名，`harness.ValidToolName` 校验）、`Command`、`Args`、`Env`，路径是命令在执行环境里看到的位置。比如外部测试任务包带来的查询接口：执行环境属于任务，不属于 harness。Claude Code 把它们写成私有文件 `mcp.json`，加 `--mcp-config <它> --strict-mcp-config`（只用这些，不读用户和项目里配置的 MCP），并用 `--allowedTools mcp__<名字>` 允许调用这些服务的全部工具；名字不合法或重名时不启动、返回永久失败。Codex 和 pi 还不支持，请求里带工具就返回包了 `harness.ErrToolsUnsupported` 的错误（属于永久失败），不会不带工具悄悄运行。
- `req.ExclusiveTools`：只给 agent `req.Tools` 里的工具，不给它自带的工具（执行命令、读写文件等），用于只该做工具允许的事的 agent。Claude Code 加 `--tools ""`；Codex 和 pi 拿不掉自带工具，请求里带它就返回包了 `harness.ErrToolsUnsupported` 的错误（永久失败），不会带着自带工具运行。
- `req.Conversation`：会话是丢弃、保留还是接着上次的继续，见下文。

三个适配器都有 `Direct` 字段：为 true 时，CLI 访问 `BaseURL` 不走环境里 `HTTP_PROXY` / `HTTPS_PROXY` 指定的代理。做法是 `harness.BypassProxy`：把接口的域名加进 `NO_PROXY`（同时设置 `no_proxy`），保留当前进程 `NO_PROXY` 里原有的条目。claude、codex、pi 都认 `NO_PROXY`（已实测）。claude 除了 `BaseURL` 还会经代理访问 api.anthropic.com（遥测、更新检查这类运行用不到的流量），所以 `Direct` 时适配器同时设置 `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`，让它什么都不经代理（已实测：经代理的请求从 2 次变为 0 次，回答照常）。
- `req.Emit(kind, data)`：上报进度。没有人监听时什么也不做。适配器不上报 CLI 的原始输出，而是把其中有意义的部分整理成这几种事件实时上报：

  | 事件 | 内容 |
  |---|---|
  | `harness.EventText`（`"text"`） | 模型写出的文字，每条 assistant 消息一条 |
  | `harness.EventTool`（`"tool"`） | agent 调用了一个工具（执行命令、读写文件等），数据是 `harness.ToolCall` 的 JSON：`id`、`name`、`input`（agent 给的参数） |
  | `harness.EventToolResult`（`"tool.result"`） | 工具返回的结果，数据是 `harness.ToolResult` 的 JSON：`id`（对应哪次调用）、`name`、`output`、`error`；输出超过 `harness.MaxToolOutput`（4000 字节）时截断，`truncated` 是省略的字节数 |
  | `harness.EventUsage`（`"usage"`） | 这次运行用掉的 token，数据是 `harness.Usage` 的 JSON：`input_tokens`、`output_tokens`、`cache_read_tokens`、`cache_write_tokens`；`Total()` 是全部之和。只有 Claude Code 上报（读自 stream-json 最后的 `result` 事件），codex、pi 还没有 |

  工具事件用 `req.EmitToolCall` 和 `req.EmitToolResult` 上报，截断由它们统一处理。pi 和 Claude Code 上报工具事件；Codex 目前只上报文字：它在 Windows 上的沙箱不让它执行任何命令，还没法按真实输出实现。
- 返回 `error` 表示这次运行失败；用 `%w` 包上 `ErrPermanent`，表示重试也没用。
- `ctx` 结束后必须尽快返回。

## 会话

`req.Conversation` 决定这次运行的会话怎么处理，让 agent 能在多次运行之间接着聊：

| 取值 | 含义 |
|---|---|
| `harness.Discard`（默认） | 会话随运行结束丢弃 |
| `harness.Keep` | 开始一段新会话，并保留下来 |
| `harness.Continue` | 接着保留下来的会话继续，继续保留 |

会话保存在这次运行的私有空间里。要接着聊，执行环境的私有空间必须是上次保留会话的那一块，工作目录也要相同；这由调用方负责（见 workspace 的 `Setup.Home`）。私有空间里只有这一段会话，所以各适配器都取"最近的一段"来续：

- Claude Code：`CLAUDE_CONFIG_DIR` 指向私有空间，续聊加 `--continue`；丢弃时加 `--no-session-persistence`。
- Codex：会话本来就在私有的 `CODEX_HOME` 里，续聊用 `codex exec resume --last`；丢弃时加 `--ephemeral`。
- pi：`--session-dir` 指向私有空间，续聊加 `--continue`；丢弃时加 `--no-session`。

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
| `harness/codex` | Codex CLI（`codex exec`），对接 OpenAI 兼容的接口；`CODEX_HOME` 放在执行环境的私有空间里，不读写用户自己的 Codex 配置；system prompt 作为 `developer_instructions` 追加；`Sandbox` 字段选 Codex 自带沙箱的模式（写进配置的 `sandbox_mode`），默认只读，要让它写文件需改成 `workspace-write` |
| `harness/pi` | pi coding agent（`pi -p --mode json`），`API` 字段选接口协议（OpenAI / Anthropic / Google）；`MaxTokens` 是模型单条回复（思考和工具调用都算在内）最多输出多少 token，不填时是 pi 的默认值 16384，agent 在一次工具调用里写一个长文件就可能超出，回复被截断时这一轮失败；配置目录放在执行环境的私有空间里，不读写用户自己的 pi 配置，key 只通过环境变量传入、不落盘；system prompt 通过 `--append-system-prompt` 追加 |

这些适配器都通过 stdin 传 prompt，system prompt 则写进执行环境的私有文件再交给 CLI，多行文本不会被 Windows 的 `.cmd` shim 转义坏。`ctx` 取消时会杀掉整个进程树，包括 Windows 上 npm shim 拉起的 node 子进程。

## 新增一种 harness

1. 新建子包 `harness/<名字>/`，实现 `harness.Harness`；
2. 只通过 `req.Env` 启动进程和读写文件；
3. 用的时候配好实例，登记到注册表。

factory 和 runner 都不需要改。

## 目录

```
harness.go      统一接口
registry.go     实例注册表
claudecode/     Claude Code 适配器
codex/          Codex 适配器
pi/             pi 适配器
internal/excerpt/  截取命令输出用于错误信息，外部无法 import
```
