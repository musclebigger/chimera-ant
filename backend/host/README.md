# host

后端服务：管理 agent 编排的组装，支持**草稿 → 测试运行 → 发布**。它是唯一有 `main`、也是唯一认识具体 agent 类型（Claude Code、Codex、pi）的地方，通过 factory 把各个 component 组装起来。只依赖 Go 标准库和本仓库的其他 module。

## 运行

```sh
cd backend/host
go run . -addr 127.0.0.1:8787 -data ../../data
```

- `-addr`：监听地址，默认 `127.0.0.1:8787`。
- `-data`：数据目录，默认是当前目录下的 `data`。

按 Ctrl+C 停止：不再接收请求，正在进行的测试运行会被取消并清理干净。

## 数据目录

```
data/
├── credentials.json       凭证，只在服务器上手工维护
├── prompts/               prompt 片段，roles/reviewer.md 就是片段 "roles/reviewer"
└── assemblies/<id>.json   每个组装一个文件
```

`credentials.json` 的格式如下。每次使用时都会重新读取，修改后不需要重启：

```json
{
  "anthropic-main": { "base_url": "https://...", "api_key": "sk-..." },
  "openai-proxy":   { "base_url": "https://.../v1", "api_key": "sk-..." }
}
```

接口里只能看到凭证的名字，不能查看或修改凭证本身。

## 组装的生命周期

1. **草稿**：可以随意修改和删除。保存时只检查 JSON 格式，字段写错会被拒绝；内容是否完整、正确，不影响保存。
2. **测试运行**：先检查组装是否就绪，然后把 workspace 复制到临时目录，在副本上组装一套编排、运行一个任务。组装用到的每个数仓都在临时目录里建成**空目录**，草稿是无状态的，不会读到也不会留下任何积累。结束后列出 agent 改动了哪些文件、往数仓里放了什么，再删除副本和数仓。**正式的 workspace 不会被改动。**
3. **发布**：检查通过后，把组装和它用到的 prompt 片段**内容**一起定版。发布后不能修改，也不能删除；之后再改片段，也不会影响已发布的组装。

"就绪"的检查项包括：workspace 是存在的绝对路径；至少有一个 agent 实例；每个实例的类型、凭证存在，模型已填写，选项是该类型支持的；引用的 prompt 片段存在；权限路径不越出 workspace，访问方式是 `read` 或 `write`；委派对象是同一组装里的实例；数仓名只用小写字母、数字、`_` 和 `-`，一个数仓只能绑定给一个实例；授权访问的数仓必须是一个完整的数仓名（不能是 `.`，也不能是数仓里的子路径），并且是同一组装里某个实例的数仓。

## 组装配置

```json
{
  "name": "代码审查",
  "spec": {
    "workspace": "D:/projects/my-repo",
    "concurrency": 4,
    "max_attempts": 1,
    "harnesses": {
      "reviewer": {
        "kind": "codex",
        "credential": "openai-proxy",
        "model": "gpt-5",
        "options": { "wire_api": "responses", "sandbox": "read-only" },
        "prompt": ["roles/reviewer", "rules/safety"],
        "warehouse": "reviewer-wh",
        "policy": {
          "files": [{ "path": ".", "access": "read" }],
          "warehouses": [{ "path": "writer-wh", "access": "read" }],
          "delegate_to": [],
          "max_children": 0,
          "max_depth": 0
        }
      }
    }
  }
}
```

`concurrency`、`max_attempts`、`max_children`、`max_depth` 填 0 或省略，表示使用默认值或不限制。

- `warehouse`：这个实例自己的数仓，agent 在里面自由建库，内容跨运行保留。省略表示没有。
- `policy.warehouses`：可以访问的别人的数仓，按整个数仓授权：`read` 能查询，`write` 还能建库、写数据。

数仓的设计见 `prd/warehouse.md`。目前只有测试运行，测试运行里数仓总是空的，所以数仓还不会真正积累数据。正式运行已发布组装的入口还没有做。

## 接口

请求和响应都是 JSON。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/kinds` | agent 类型及各自支持的选项，例如 `{"codex": {"options": ["sandbox", "wire_api"]}}` |
| GET | `/api/credentials` | 凭证名列表 |
| GET | `/api/prompts` | 片段名列表 |
| GET | `/api/prompts/{name}` | 读取片段，返回 `{"name", "text"}` |
| PUT | `/api/prompts/{name}` | 新建或修改片段，请求体 `{"text"}` |
| DELETE | `/api/prompts/{name}` | 删除片段 |
| GET | `/api/assemblies` | 组装列表 |
| POST | `/api/assemblies` | 新建草稿，请求体 `{"name", "spec"}` |
| GET | `/api/assemblies/{id}` | 读取组装 |
| PUT | `/api/assemblies/{id}` | 修改草稿，请求体 `{"name", "spec"}` |
| DELETE | `/api/assemblies/{id}` | 删除草稿 |
| GET | `/api/assemblies/{id}/problems` | 就绪检查，返回 `{"problems": [...]}`，为空表示就绪 |
| POST | `/api/assemblies/{id}/test-runs` | 开始测试运行，请求体 `{"harness", "input", "timeout_seconds"}` |
| POST | `/api/assemblies/{id}/publish` | 发布 |
| GET | `/api/test-runs?assembly={id}` | 测试运行列表，可按组装筛选 |
| GET | `/api/test-runs/{id}` | 测试运行详情 |
| POST | `/api/test-runs/{id}/cancel` | 取消测试运行 |
| GET | `/api/test-runs/{id}/events` | 实时事件（SSE） |

列表类接口在没有数据时返回 `[]`，不会返回 `null`。

### 测试运行

```json
{
  "id": "...",
  "assembly": "...",
  "harness": "reviewer",
  "input": "...",
  "state": "succeeded",
  "output": "agent 的回复",
  "error": "失败时的原因",
  "changes": [
    { "path": "src/a.go", "kind": "modified", "text": true, "before": "...", "after": "..." },
    { "path": "logo.png", "kind": "added",    "text": false }
  ],
  "warehouse_changes": [
    { "path": "reviewer-wh/README.md", "kind": "added", "text": true, "after": "..." },
    { "path": "reviewer-wh/findings.db", "kind": "added", "text": false }
  ],
  "started_at": "...",
  "ended_at": "..."
}
```

- `state` 是任务状态：`queued`、`running`、`succeeded`、`failed`、`cancelled`、`timed_out` 等。`ended_at` 有值时，测试运行已经结束，`changes` 已经填好。
- `changes` 按路径排序，`kind` 是 `added`、`modified` 或 `deleted`。文本文件（不超过 1 MiB）带上改动前后的内容，`text` 为 true；二进制文件和超大文件只给出路径和改动类型。
- `warehouse_changes` 是 agent 往数仓里放的文件，路径以数仓名开头。测试运行时数仓是空的，所以这里都是 `added`。
- 测试运行的记录只保存在内存里，服务重启后就没有了。

### 实时事件

`/api/test-runs/{id}/events` 是 SSE 流：先补发这次测试运行已经发生的所有事件，再实时推送新事件；运行结束后发送 `event: end` 并关闭连接。所以任何时候订阅，都能看到完整过程。每条事件是：

```json
{ "task": "任务 id", "kind": "state.running", "data": "", "time": "..." }
```

`kind` 为 `state.<状态>` 表示任务状态变化，`retry` 表示重试，`blocked` 表示在排队等待资源（`data` 里是原因），`text` 是模型写出的文字（每条一条消息），其余是 agent 上报的其他进度。委派出去的子任务的事件也在这个流里，用 `task` 区分。

### 错误

错误统一返回 `{"error": "..."}`：

| 状态码 | 含义 |
|---|---|
| 400 | 请求格式不对：JSON 有误、出现未知字段、缺少名字、片段名不合法、指定的 agent 实例不存在 |
| 404 | 找不到 |
| 409 | 修改、删除或重复发布已发布的组装；取消已结束的测试运行 |
| 422 | 组装没有就绪，另外返回 `"problems": [...]` 列出全部问题 |

## 测试

```sh
go test -skip E2E ./...     # 用假的 agent 验证全部接口和流程
go test -run E2E -v .       # 用真实的 pi 走一遍：草稿 → 测试运行 → 发布，读取 backend/.env
```
