# host

后端服务：管理 agent 编排的组装，支持**草稿 → 测试运行 → 发布 → 部署**。它是唯一有 `main`、也是唯一认识具体 agent 类型（Claude Code、Codex、pi）的地方，通过 factory 把各个 component 组装起来，再通过 runner 调度运行。只依赖 Go 标准库和本仓库的其他 module（collaboration 另外依赖 A2A 官方 Go SDK）。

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
├── assemblies/<id>.json   每个组装一个文件
├── test-runs/<id>/        每次测试运行一个目录，见下文"测试运行"
└── deployments/<id>/      每个部署一个目录，见下文"部署"
```

`credentials.json` 的格式如下。每次使用时都会重新读取，修改后不需要重启：

```json
{
  "anthropic-main": { "base_url": "https://...", "api_key": "sk-..." },
  "openai-proxy":   { "base_url": "https://.../v1", "api_key": "sk-..." },
  "ark":            { "base_url": "https://ark.cn-beijing.volces.com", "api_key": "...", "direct": true }
}
```

`direct` 为 true 时，agent 访问这个接口不走服务进程环境里 `HTTP_PROXY` / `HTTPS_PROXY` 指定的代理：启动 CLI 时把接口的域名加进 `NO_PROXY`（保留环境里原有的条目）。适合代理只该用于国外接口、而这个接口在国内的情况。省略表示照常走代理。

接口里只能看到凭证的名字，不能查看或修改凭证本身。

## 组装的生命周期

1. **草稿**：可以随意修改和删除。保存时只检查 JSON 格式，字段写错会被拒绝；内容是否完整、正确，不影响保存。
2. **测试运行**：先检查组装是否就绪，然后把请求里指定的 workspace 目录复制到这次运行自己的目录里，在副本上组装一套编排，把输入作为用户的消息交给协作的入口（也可以指定别的实例，从它开始单独测试），开始一次**协作**：agent 们按组装的协作方式互相派活、追问、转交、发言或发布，直到这个实例回答用户（见下文和 factory、runner 的说明）。组装用到的每个数仓都在这次运行的目录里建成**空目录**，草稿是无状态的，不会读到别的运行的积累；agent 的会话也保存在这次运行的目录里。结束后列出 agent 改动了哪些文件、往数仓里放了什么。副本、数仓、会话和完整的事件记录都**保留**在这次运行的目录里，供事后查看，直到删除这次测试运行。**指定的 workspace 目录不会被改动。**
3. **发布**：检查通过后，把组装和它用到的 prompt 片段**内容**一起定版。发布后不能修改；之后再改片段，也不会影响已发布的组装。要改就复制成新草稿，再发布一个新版本。
4. **部署**：把已发布的组装放进它自己的空间里长期使用，见下文"部署"。

草稿和已发布的组装都可以删除，删除时它的测试运行连同目录一起删除；有部署在运行它、或者它有测试运行正在进行时不能删除。

组装里不写 workspace：它描述的是一支团队，和在哪台机器、对着哪个目录干活无关，权限里的路径都相对于运行时给它的 workspace。

"就绪"的检查项包括：至少有一个 agent 实例；实例名不含 `"`、`<`、`>`（agent 之间用名字互相称呼，会出现在 `<send to="名字">` 这样的标签里）；每个实例的类型、凭证存在，模型已填写，选项是该类型支持的、取值合法；引用的 prompt 片段存在；权限路径不越出 workspace，访问方式是 `read` 或 `write`；协作方式符合它的类型的规则（见下文）；数仓名只用小写字母、数字、`_` 和 `-`，一个数仓只能绑定给一个实例；授权访问的数仓必须是一个完整的数仓名（不能是 `.`，也不能是数仓里的子路径），并且是同一组装里某个实例的数仓。

## 组装配置

```json
{
  "name": "代码审查",
  "spec": {
    "concurrency": 4,
    "max_rounds": 30,
    "collaboration": { "type": "supervisor", "entry": "lead" },
    "harnesses": {
      "lead": {
        "kind": "claude-code",
        "credential": "anthropic-main",
        "model": "claude-sonnet-5-5",
        "prompt": ["roles/lead"],
        "warehouse": "lead-wh",
        "policy": {
          "files": [{ "path": ".", "access": "read" }]
        }
      },
      "reviewer": {
        "kind": "codex",
        "credential": "openai-proxy",
        "model": "gpt-5",
        "options": { "wire_api": "responses", "sandbox": "read-only" },
        "description": "审查代码改动，指出问题",
        "prompt": ["roles/reviewer", "rules/safety"],
        "warehouse": "reviewer-wh",
        "policy": {
          "files": [{ "path": ".", "access": "read" }],
          "warehouses": [{ "path": "lead-wh", "access": "read" }]
        }
      }
    }
  }
}
```

`concurrency`、`max_rounds` 填 0 或省略，表示使用默认值（`concurrency` 默认 4，`max_rounds` 默认 50）。

- `concurrency`：一次协作里最多同时运行几轮。轮次失败不会重试：harness 自己会重试 API 出错这类临时故障。

- `max_rounds`：一次协作里所有 agent 加起来最多运行几轮，超过就让协作失败，防止停不下来。
- `collaboration`：实例之间怎么协作，见下一节。
- `description`：这个实例做什么，和它协作的 agent 会在协作说明里看到。

- `warehouse`：这个实例自己的数仓，agent 在里面自由建库，内容跨运行保留。省略表示没有。
- `policy.warehouses`：可以访问的别人的数仓，按整个数仓授权：`read` 能查询，`write` 还能建库、写数据。

数仓的设计见 `prd/warehouse.md`。目前只有测试运行，测试运行里数仓总是空的，所以数仓还不会真正积累数据。正式运行已发布组装的入口还没有做。

### 协作方式

`collaboration.type` 是组装的第一层规则：先定类型，实例之间谁能联系谁就由类型和它的结构推出来，不单独配置。`entry` 是用户的输入交给的实例。

| 类型 | 结构 | 规则（就绪检查） | 运行机制 |
|---|---|---|---|
| `solo` 单 agent | `entry` | 只有一个实例 | 消息 |
| `supervisor` 主控 | `entry` 是主控，其余是 worker | 至少两个实例；主控能联系所有 worker，worker 不能联系任何人 | 消息 |
| `hierarchy` 层级 | `entry` 是树根，`parents` 给其余每个实例指定上级 | 除树根外每个实例都有上级，树根没有；上级是同一组装里的其他实例，不能绕成环；上级能联系直接下属 | 消息 |
| `swarm` 接力 | `entry` 和 `links`（谁能转交给谁） | 至少两个实例；不能连向自己；从入口沿 `links` 能到达每个实例 | 只转交 |
| `group_chat` 群聊 | `entry` 是主持人，其余是成员 | 至少两个实例；主持人能把发言权交给每个成员 | 群聊 |
| `bus` 总线 | `entry` 和 `topics`（每个话题的 `publishers` 和 `subscribers`） | 至少一个话题；话题名只用 a-z、0-9、`_`、`.`、`-`；每个话题至少一个发布者和一个订阅者，且不能只有发布者自己读；入口必须能发布到某个话题；其他实例都要订阅某个话题 | 总线 |
| `custom` 自定义 | `links`（谁能联系谁），`entry` 可选 | 不能连向自己；没有 `entry` 时测试运行必须指定实例 | 消息 |

每种类型只能写它用到的结构字段，写了别的（比如主控写了 `parents`）也算没就绪。旧的、没有 `collaboration` 的组装在就绪检查里会提示 `collaboration.type: required`，选好类型就行。

## 接口

请求和响应都是 JSON。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/kinds` | agent 类型及各自支持的选项，例如 `{"codex": {"options": ["sandbox", "wire_api"]}}`。pi 的 `max_tokens` 是模型单条回复最多输出多少 token（大于 0 的整数，不填时是 pi 的默认值 16384），见 harness 的说明 |
| GET | `/api/credentials` | 凭证名列表 |
| GET | `/api/prompts` | 片段名列表 |
| GET | `/api/prompts/{name}` | 读取片段，返回 `{"name", "text"}` |
| PUT | `/api/prompts/{name}` | 新建或修改片段，请求体 `{"text"}` |
| DELETE | `/api/prompts/{name}` | 删除片段 |
| GET | `/api/assemblies` | 组装列表 |
| POST | `/api/assemblies` | 新建草稿，请求体 `{"name", "spec"}` |
| GET | `/api/assemblies/{id}` | 读取组装 |
| PUT | `/api/assemblies/{id}` | 修改草稿，请求体 `{"name", "spec"}` |
| DELETE | `/api/assemblies/{id}` | 删除组装（草稿或已发布的），连同它的测试运行；有部署在运行它、或者它有测试运行正在进行时不能删除 |
| GET | `/api/assemblies/{id}/problems` | 就绪检查，返回 `{"problems": [...]}`，为空表示就绪 |
| POST | `/api/assemblies/{id}/test-runs` | 开始测试运行，请求体 `{"workspace", "harness", "input", "timeout_seconds"}`；`workspace` 是要复制的目录的绝对路径，必填；`harness` 省略时交给协作的入口；`timeout_seconds` 为 0 或省略表示不限 |
| POST | `/api/assemblies/{id}/publish` | 发布 |
| GET | `/api/test-runs?assembly={id}` | 测试运行列表，可按组装筛选 |
| GET | `/api/test-runs/{id}` | 测试运行详情 |
| POST | `/api/test-runs/{id}/cancel` | 取消测试运行 |
| DELETE | `/api/test-runs/{id}` | 删除已结束的测试运行，连同它的目录 |
| GET | `/api/test-runs/{id}/events` | 实时事件（SSE） |
| GET | `/api/deployments` | 部署列表 |
| POST | `/api/deployments` | 部署已发布的组装，请求体 `{"name", "assembly", "workspace"}`；`workspace` 可选，是要复制成部署 workspace 的目录的绝对路径，省略时从空目录开始 |
| GET | `/api/deployments/{id}` | 读取部署 |
| DELETE | `/api/deployments/{id}` | 删除部署，连同它的目录；有任务在排队或运行时不能删除 |
| GET | `/api/deployments/{id}/tasks` | 部署的任务，按派出的先后排列 |
| POST | `/api/deployments/{id}/tasks` | 派任务，请求体 `{"harness", "input", "timeout_seconds"}`；`harness` 省略时交给协作的入口；`timeout_seconds` 从开始运行算起，为 0 或省略表示不限 |
| GET | `/api/deployments/{id}/tasks/{task}` | 任务详情 |
| POST | `/api/deployments/{id}/tasks/{task}/cancel` | 撤销排队中的任务（它不会运行），或取消正在运行的任务 |
| GET | `/api/deployments/{id}/tasks/{task}/events` | 任务的实时事件（SSE），格式和测试运行的一样 |
| GET | `/api/deployments/{id}/files/{tree}` | 部署里一棵树的文件列表：`tree` 是 `warehouses` 或 `workspace`；每项 `{"path", "size", "modified"}` |
| GET | `/api/deployments/{id}/files/{tree}/{path}` | 读取一个文件：不超过 1 MiB 的文本文件带上 `text`，其他文件只有大小和修改时间 |

列表类接口在没有数据时返回 `[]`，不会返回 `null`。

### 测试运行

```json
{
  "id": "...",
  "assembly": "...",
  "harness": "lead",
  "workspace": "D:/projects/my-repo",
  "input": "...",
  "state": "succeeded",
  "output": "lead 给用户的回答",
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

- `harness` 是输入交给的实例（请求里没有指定时就是协作的入口），`output` 是它最后给用户的回答：完成任务的结果，或者向用户提的问题（看事件流里它最后一条给用户的消息是 completed 还是 input-required）。测试运行目前不能回答这个问题。
- `state` 是测试运行的状态：开始后是 `running`，结束时是 `succeeded`、`failed`、`cancelled` 或 `timed_out`。`ended_at` 有值时，测试运行已经结束，`changes` 已经填好。
- `changes` 按路径排序，`kind` 是 `added`、`modified` 或 `deleted`。文本文件（不超过 1 MiB）带上改动前后的内容，`text` 为 true；二进制文件和超大文件只给出路径和改动类型。
- `warehouse_changes` 是 agent 往数仓里放的文件，路径以数仓名开头。测试运行时数仓是空的，所以这里都是 `added`。
- `workspace` 是这次运行复制的目录。

每次测试运行都在数据目录下有一个自己的目录，运行就在这里进行，结束后什么都不删：

```
test-runs/<id>/
├── run.json        上面这份记录：开始时写一次，结束时写最终结果
├── events.jsonl    全部事件，每行一条，事件发生时就写入，中途崩溃也不丢已发生的部分
├── workspace/      workspace 副本，agent 改动后的样子
├── warehouses/     各个数仓，原样保留（包括 SQLite 数据库）
└── conversations/  各个 agent 的会话
```

服务启动时从这些目录恢复测试运行列表，事件也能照常回放。服务在某次运行中途停止的话，下次启动时这次运行记为 `failed`，`error` 说明服务在它结束前停止了。不需要的测试运行用 `DELETE /api/test-runs/{id}` 删除，它的目录一起删掉；正在运行的不能删除，要先取消。

### 实时事件

`/api/test-runs/{id}/events` 是 SSE 流：先补发这次测试运行已经发生的所有事件，再实时推送新事件；运行结束后发送 `event: end` 并关闭连接。所以任何时候订阅，都能看到完整过程。每条事件是：

```json
{ "task": "轮次 id", "agent": "collector-1", "kind": "tool", "data": "{\"id\":\"call_1\",\"name\":\"bash\",\"input\":{\"command\":\"ls\"}}", "time": "..." }
```

`task` 是测试运行的 id 时，是这次运行自己的事件：`state.running` 表示开始，`state.<状态>` 表示结束时的状态，`a2a.status` 是协作里的一条消息（`data` 是 A2A 的 `TaskStatusUpdateEvent`，`metadata.from` / `metadata.to` 是发送方和接收方，`""` 表示用户）。其余事件属于协作中的某一轮，`task` 是轮次的 id，`agent` 是跑这一轮的 agent：`blocked` 表示这一轮在等写权限（`data` 里说明在等谁），`state.running` 表示开始，`text` 是模型写出的文字（每条一条消息），`tool` 是 agent 调用的工具，`tool.result` 是工具返回的结果（`data` 的格式见 harness），`state.succeeded` / `state.failed` / `state.cancelled` 表示结束，其余是 agent 上报的其他进度。

### 部署

部署把一个**已发布**的组装放进它自己的空间：任务一个接一个地在这里运行，都用同一个 workspace 和同一组数仓，**前一个任务留下的东西，后一个任务接着用**。比如先派一个收集资料的任务，资料留在数仓里，之后再派的问答任务直接查这些资料。

```
deployments/<id>/
├── deployment.json   部署：名字、运行哪个已发布的组装、workspace 复制自哪里
├── workspace/        部署的 workspace：创建时复制自指定的目录（原目录不会被改动），或从空目录开始
├── warehouses/       各个数仓，跨任务一直保留
├── conversations/    各个 agent 的会话
└── tasks/<id>/
    ├── task.json     任务：派出、开始、结束时各写一次
    └── events.jsonl  任务的全部事件，发生时就写入
```

- **按顺序运行**：每个部署有一个执行者，按派出的先后一次运行一个任务，前面还有任务时后派的排队等待（`state` 为 `queued`）。每个任务是一次协作，和测试运行一样：输入作为用户的消息交给指定的实例（默认是入口），直到这个实例回答用户。
- **每个任务是新的协作**：agent 的会话不跨任务延续，长期的积累都在数仓和 workspace 里。
- **用的是定版的组装**：任务开始时按已发布的组装组装一次，凭证在这时读取；组装需要就绪，否则任务失败，`error` 里列出问题。
- **跨重启**：服务启动时从这些目录恢复部署和任务。排队中的任务继续按顺序运行；服务在某个任务运行中途停止的话，下次启动时它记为 `failed`，`error` 说明服务在它结束前停止了。正常停止服务时，正在运行的任务被取消（`cancelled`）。
- **撤销和取消**：排队中的任务可以撤销，它不会运行；正在运行的任务可以取消。
- 部署里的 agent 和测试运行时一样，在本地直接运行，没有隔离（见 harness 和 workspace 的说明）。

任务的记录：

```json
{
  "id": "...",
  "deployment": "...",
  "harness": "lead",
  "input": "...",
  "state": "succeeded",
  "output": "lead 给用户的回答",
  "error": "失败时的原因",
  "queued_at": "...",
  "started_at": "...",
  "ended_at": "..."
}
```

`state` 先是 `queued`，轮到它时是 `running`，结束时是 `succeeded`、`failed`、`cancelled` 或 `timed_out`。

### 错误

错误统一返回 `{"error": "..."}`：

| 状态码 | 含义 |
|---|---|
| 400 | 请求格式不对：JSON 有误、出现未知字段、缺少名字、片段名不合法、workspace 不是存在的目录的绝对路径、指定的 agent 实例不存在、协作没有入口又没有指定实例、部署的组装不存在或没有发布、文件树或文件路径不合法 |
| 404 | 找不到 |
| 409 | 修改或重复发布已发布的组装；删除有部署在运行、或有测试运行正在进行的组装；取消已结束的测试运行或任务；删除还在运行的测试运行；删除还有任务在排队或运行的部署 |
| 422 | 组装没有就绪，另外返回 `"problems": [...]` 列出全部问题 |

## 测试

```sh
go test -skip E2E ./...     # 用假的 agent 验证全部接口和流程
go test -run E2E -v .       # 用真实的 pi 走一遍：草稿 → 测试运行 → 发布，读取 backend/.env
```
