# host

后端服务：管理 agent 编排的组装，支持**草稿 → 测试运行 → 发布**。它是唯一有 `main`、也是唯一认识具体 agent 类型（Claude Code、Codex、pi）的地方，通过 factory 把各个 component 组装起来，再通过 runner 调度运行。只依赖 Go 标准库和本仓库的其他 module（collaboration 另外依赖 A2A 官方 Go SDK）。

## 运行

```sh
cd backend/host
go run . -addr 127.0.0.1:8787 -data ../../data
```

- `-addr`：监听地址，默认 `127.0.0.1:8787`。
- `-data`：数据目录，默认是当前目录下的 `data`。
- `-assistant-credential`、`-assistant-model`：语义面板助理运行用的凭证（`credentials.json` 里的名字）和模型，见下文"语义面板助理"。不给就没有助理，面板其余照常。
- `-origin`：除本机（`localhost` 和回环地址）之外，语义面板从哪个来源提交的纠正也接受，比如 `https://panel.example`；可以写多次。
- `-knowledge`：Knowledge Control Plane 观测的知识库（Knowledge Runtime 的 SQLite 数据库），默认是数据目录下的 `knowledge.db`，没有就建一个空的。可以指向别处的库，比如一次运行留下的 `knowledge.db`。
- `-task-agents`、`-workers`、`-semantic`：Evaluation 运行用的三份**已发布**组装的 ID，分别是 Task Agents、Worker 运行组和 Semantic Agents，见下文“Evaluation”。三个都给，Task Board 才把题交给 Evaluation；都不给，交来的题只登记。只给一部分，或者组装没发布、不就绪、不合它那个空间的约定，或者 Task Board 打不开，服务不启动，并写明原因。
- `-worker-groups`：Evaluation 里同时干活的 Worker 运行组数，默认 2。
- `-harbor`：harbor 命令，按每道题自己的 verifier 判分（在 Docker 里）。不给时，带判分的题一律判失败，不判分的题照常回答；给了 `-harbor` 却没给三份组装，服务不启动。

一个数据目录同一时间只给一个服务用：服务启动时先独占数据目录（持有其中的 `.lock`，进程退出时由操作系统释放），再绑定监听地址，两样都拿到之后才打开目录里的任何东西。另一个服务在用这个数据目录，或者地址被占用时，服务不启动，目录里已有的东西一个字节也不动（至多新建数据目录和 `.lock`）。不独占的话，后起的服务打开看板时，会把前一个服务正在做的题记为中断。

按 Ctrl+C 停止：不再接收请求，正在进行的测试运行和 Evaluation 会被取消并清理干净。

### 给 agent 的工具服务

第一个参数是工具服务的名字时，host 不提供 HTTP 服务，而是在 stdio 上以 MCP 提供这一组工具，供 agent 的 harness 启动：

- `host kcp-tools -knowledge <知识库>`：语义面板助理的工具，见下文"语义面板助理"。
- `host taskpack-tools -package <任务包目录> -grant <数据源,…> [-usage <文件>]`：一个任务的外部测试任务包（[entry/taskpack](../entry/)）。只授权 `-grant` 列出的数据源，只读，受任务包的计算配额约束；给了 `-usage` 时，查询次数记在这个文件里，工具服务重新启动后接着计数。
- `host semantic-tools -knowledge <知识库> [-inherited <本体包文件>]`：Semantic Agents 读语义层用的工具（[agents/semanticagents](../agents/semanticagents/) 的 `ServeLayer`）。知识库以只读方式打开，每个工具都读最新版本；`-inherited` 可选，是这次运行起草本体时参考的本体包写到的文件，每次调用时读：工具启动后才写进去也行，文件不在就是没有，但它所在的目录必须在；不给就是不参考本体包，Evaluation 现在就不给。
- `host knowledge-tools -knowledge <知识库> -version <语义版本> -max-asks <次数> -usage <文件> -reads <文件>`：Task Agents 问数用的语义层（[agents/taskagents](../agents/taskagents/)）。知识库以只读方式打开：不建库、不迁移、拒绝写入，服务结束后数据库不变；没有现成的知识库就不启动。固定在 `-version` 这个语义版本上读；一次决定最多问 `-max-asks` 次，次数记在 `-usage` 文件里，这次决定的成员启动的每个工具服务一起计数，逐次加锁，同时问也不会超额；成功读到语义层的次数另记在 `-reads` 文件里，回答以此为依据。五个参数都必填。

## 数据目录

```
data/
├── .lock                  正在用这个目录的服务持有它，见上文
├── credentials.json       凭证，只在服务器上手工维护
├── prompts/               prompt 片段，roles/reviewer.md 就是片段 "roles/reviewer"
├── assemblies/<id>.json   每个组装一个文件
├── test-runs/<id>/        每次测试运行一个目录，见下文"测试运行"
├── trace.db               人类行为事件，见下文"人类行为记录"
├── knowledge.db           知识库（不用 -knowledge 另指时），见下文"语义面板"
├── taskboard/             Task Board：每份提交一个目录，加上下载缓存 .cache/，见下文"Task Board"
├── evaluations/<提交>/    Evaluation：这份提交的题共用的 knowledge.db，每次 Evaluation 一个目录，见下文"Evaluation"
├── harbor/                Harbor 判分的 job，每个回答一个
└── kcp-assistant/<id>/    语义面板助理的每段对话：conversation.json、events.jsonl、agent 自己的会话（home/）和空的工作目录（work/）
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
2. **测试运行**：先检查组装是否就绪，然后把请求里指定的 workspace 目录复制到这次运行自己的目录里，在副本上组装一套编排，把输入作为用户的消息交给协作的入口（也可以指定别的实例，从它开始单独测试），开始一次**协作**：agent 们按组装的协作方式互相派活、追问、转交、发言或发布，直到这个实例回答用户（见下文和 factory、runner 的说明）。agent 的会话保存在这次运行的目录里。副本、会话和完整的事件记录都**保留**在这次运行的目录里，供事后查看，直到删除这次测试运行。**指定的 workspace 目录不会被改动。**
3. **发布**：检查通过后，把组装和它用到的 prompt 片段**内容**一起定版。发布后不能修改；之后再改片段，也不会影响已发布的组装。要改就复制成新草稿，再发布一个新版本。

草稿和已发布的组装都可以删除，删除时它的测试运行连同目录一起删除；它有测试运行正在进行时不能删除。

组装里不写 workspace：它描述的是一支团队，和在哪台机器、对着哪个目录干活无关，权限里的路径都相对于运行时给它的 workspace。

### 由运行空间提供的实例

Semantic Agents 的总线里有两个实例不调用模型，由运行这个空间的代码提供（[agents/semanticagents](../agents/semanticagents/)）：`knowledge-runner` 是 Knowledge Runner 的入口，`knowledge-runtime` 是 Knowledge Runtime 的入口实例。组装里写成这两种类型：

- 不写凭证、模型、选项、提示词、权限；
- 只能出现在总线（`bus`）组装里，各最多一个，两种都有或都没有；`knowledge-runner` 必须是协作的入口；
- 这样的总线按 [agents/semanticagents](../agents/semanticagents/) 的约定排话题，每个成员有自己的 `receipts.<成员名>` 话题，所以成员名也要符合话题名的写法（小写字母、数字和 `_.-`）；
- 带它们的组装只能作为 Semantic Agents 空间在 Evaluation 里运行（见下文“Evaluation”），测试运行会拒绝它（400），因为测试运行给不了它们代表的 Knowledge Runner 和 Knowledge Runtime；
- `GET /api/kinds` 列出它们并标明 `"space": true`，前端的组装编辑器据此让人选用，不显示它们不接受的字段，也不提供测试运行；
- 发布前的就绪检查只管下面列的检查项，以及这两种实例的字段为空、只在总线里、成对且各一个、`knowledge-runner` 是入口。话题、提示词合不合 Semantic Agents 的约定，在服务用 `-semantic` 指定它启动时才检查；成员缺回执话题，到运行时才会被空间拒绝，编辑器会提示。

"就绪"的检查项包括：至少有一个 agent 实例；实例名不含 `"`、`<`、`>`（agent 之间用名字互相称呼，会出现在 `<send to="名字">` 这样的标签里）；每个实例的类型、凭证存在，模型已填写，选项是该类型支持的、取值合法（由运行空间提供的实例见上文）；引用的 prompt 片段存在；权限路径不越出 workspace，访问方式是 `read` 或 `write`；协作方式符合它的类型的规则（见下文）。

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
        "policy": {
          "files": [{ "path": ".", "access": "read" }]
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
- `policy.files`：实例在 workspace 里能读写的路径，`read` 或 `write`，按目录继承。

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

请求和响应都是 JSON，向 Task Board 提交任务除外（请求体是 zip）。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/kinds` | 实例类型及各自支持的选项，例如 `{"codex": {"options": ["sandbox", "wire_api"]}}`；由运行空间提供的类型带 `"space": true`，例如 `{"knowledge-runner": {"options": [], "space": true}}`。pi 的 `max_tokens` 是模型单条回复最多输出多少 token（大于 0 的整数，不填时是 pi 的默认值 16384），见 harness 的说明 |
| GET | `/api/credentials` | 凭证名列表 |
| GET | `/api/prompts` | 片段名列表 |
| GET | `/api/prompts/{name}` | 读取片段，返回 `{"name", "text"}` |
| PUT | `/api/prompts/{name}` | 新建或修改片段，请求体 `{"text"}` |
| DELETE | `/api/prompts/{name}` | 删除片段 |
| GET | `/api/assemblies` | 组装列表 |
| POST | `/api/assemblies` | 新建草稿，请求体 `{"name", "spec"}` |
| GET | `/api/assemblies/{id}` | 读取组装 |
| PUT | `/api/assemblies/{id}` | 修改草稿，请求体 `{"name", "spec"}` |
| DELETE | `/api/assemblies/{id}` | 删除组装（草稿或已发布的），连同它的测试运行；它有测试运行正在进行时不能删除 |
| GET | `/api/assemblies/{id}/problems` | 就绪检查，返回 `{"problems": [...]}`，为空表示就绪 |
| POST | `/api/assemblies/{id}/test-runs` | 开始测试运行，请求体 `{"workspace", "harness", "input", "timeout_seconds"}`；`workspace` 是要复制的目录的绝对路径，必填；`harness` 省略时交给协作的入口；`timeout_seconds` 为 0 或省略表示不限 |
| POST | `/api/assemblies/{id}/publish` | 发布 |
| GET | `/api/test-runs?assembly={id}` | 测试运行列表，可按组装筛选 |
| GET | `/api/test-runs/{id}` | 测试运行详情 |
| POST | `/api/test-runs/{id}/cancel` | 取消测试运行 |
| DELETE | `/api/test-runs/{id}` | 删除已结束的测试运行，连同它的目录 |
| GET | `/api/test-runs/{id}/events` | 实时事件（SSE） |
| GET | `/api/taskboard/submissions` | Task Board：`{"evaluation", "submissions"}`，`evaluation` 说明看板会不会把题交给 Evaluation，`submissions` 是交过的任务，按交来的顺序，每道题带状态和分数，见下文"Task Board" |
| POST | `/api/taskboard/submissions?by=&name=` | 交一个 Harbor 任务或 dataset，请求体是 zip；`by` 是登记人，必填；登记成功返回 201 和这份提交 |
| GET | `/api/taskboard/submissions/{id}` | 一份提交 |
| GET | `/api/evaluations/{id}` | 观察一次 Evaluation（只读）：看板上的题与状态、记录的状态、按空间组织的摘要，见下文"观察 Evaluation" |
| GET | `/api/evaluations/{id}/events` | 一次 Evaluation 的记录，SSE，可从某个序号续接，见下文"观察 Evaluation" |
| POST | `/api/trace/events` | 记录一个人类行为事件，立即返回 202，见下文"人类行为记录" |
| GET | `/api/trace/events` | 记下的事件，可按 `actor`、`run`、`plane`、`kind`、`target`、`result` 筛选 |
| GET | `/api/trace/health` | 记录情况：已保存、重复、丢弃、失败的数目和最近的丢失 |
| GET | `/api/evaluations/{id}/kcp` | 一次 Evaluation 的语义层是谁的、到了哪一步，见下文"Evaluation 的语义面板" |
| GET | `/api/evaluations/{id}/kcp/...` | 只读地看这个语义层：`overview`、`objects`、`object`、`graph`、`diff`、`runs`、`corrections`，参数和返回同下面 `/api/kcp` 的同名接口 |
| GET | `/api/kcp/overview` | 语义层现在的样子：语义版本与本体版本、各类对象按状态计数、语义域、开着的未解决项和待复核数、待组织的量、运行与纠正按状态计数 |
| GET | `/api/kcp/scopes` | 每类对象能按哪些范围筛选：`domain`、`index`、`concept` |
| GET | `/api/kcp/objects?kind=` | 某类对象，可按 `version`、`domain`、`index`（连同下级索引）、`concept`、`q`（ID 或内容里的词）筛选；范围对这类对象不适用时返回 400 |
| GET | `/api/kcp/object?kind=&id=` | 一个对象（ID 放在查询参数里：任何字符串都是 ID，包括 `.`、`..` 和带转义的，放进路径会被规范化掉）和判断它需要的东西：节点和关系的证据链、局部关系、组织在它下面的对象、证据关联到的对象、索引的组织状态、复核记录、到这个版本为止的变化；可带 `version` |
| GET | `/api/kcp/graph` | 知识图谱：范围里的节点（按 `domain`、`index`、`concept`），或以 `focus` 节点为中心 `depth` 步（1 到 3，默认 1）之内的节点，连同它们的概念和关系、归并、综合依据；范围和中心不同时给；`limit` 是最多几个节点（默认 300），超出时 `Truncated` 为 true；可带 `version` |
| GET | `/api/kcp/diff` | Semantic Diff：提案（包括无变化、被拒的）和它实际做出的变化，最新的在前；可按 `run`、`status`、`from`、`until`、`kind`、`object`、`type`、`limit` 筛选 |
| GET | `/api/kcp/runs` | Semantic Run 的记录 |
| GET | `/api/kcp/corrections` | 人工纠正的正式记录，可按 `run`、`status` 筛选 |
| GET | `/api/kcp/assistant` | 助理能不能用、为什么不能用、用的模型 |
| GET | `/api/kcp/assistant/conversations?person=` | 某人的对话，最新的在前 |
| POST | `/api/kcp/assistant/conversations` | 开始一段对话，请求体 `{"person"}` |
| POST | `/api/kcp/assistant/conversations/{id}/questions` | 问一个问题，请求体 `{"text", "context"}`，立即返回 202；同一段对话一次只答一个问题，正在答时返回 409 |
| POST | `/api/kcp/assistant/conversations/{id}/cancel` | 停下正在答的问题 |
| GET | `/api/kcp/assistant/conversations/{id}/events` | 对话里发生的一切（SSE）：先回放全部，再实时推送 |
| GET | `/api/kcp/contracts` | 每种纠正能用的操作（带全部字段的空白模板）和能作废的对象种类 |
| POST | `/api/kcp/corrections` | 提交一次纠正，见下文"语义面板" |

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
  "started_at": "...",
  "ended_at": "..."
}
```

- `harness` 是输入交给的实例（请求里没有指定时就是协作的入口），`output` 是它最后给用户的回答：完成任务的结果，或者向用户提的问题（看事件流里它最后一条给用户的消息是 completed 还是 input-required）。测试运行目前不能回答这个问题。
- `state` 是测试运行的状态：开始后是 `running`，结束时是 `succeeded`、`failed`、`cancelled` 或 `timed_out`。`ended_at` 有值时，测试运行已经结束。
- `workspace` 是这次运行复制的目录。agent 改动后的副本留在这次运行的目录里（见下）。

每次测试运行都在数据目录下有一个自己的目录，运行就在这里进行，结束后什么都不删：

```
test-runs/<id>/
├── run.json        上面这份记录：开始时写一次，结束时写最终结果
├── events.jsonl    全部事件，每行一条，事件发生时就写入，中途崩溃也不丢已发生的部分
├── workspace/      workspace 副本，agent 改动后的样子
└── conversations/  各个 agent 的会话
```

服务启动时从这些目录恢复测试运行列表，事件也能照常回放。服务在某次运行中途停止的话，下次启动时这次运行记为 `failed`，`error` 说明服务在它结束前停止了。不需要的测试运行用 `DELETE /api/test-runs/{id}` 删除，它的目录一起删掉；正在运行的不能删除，要先取消。

### 实时事件

`/api/test-runs/{id}/events` 是 SSE 流：先补发这次测试运行已经发生的所有事件，再实时推送新事件；运行结束后发送 `event: end` 并关闭连接。所以任何时候订阅，都能看到完整过程；重连也从头补发。每条事件是：

```json
{ "seq": 3, "task": "轮次 id", "agent": "collector-1", "kind": "tool", "data": "{\"id\":\"call_1\",\"name\":\"bash\",\"input\":{\"command\":\"ls\"}}", "time": "..." }
```

`task` 是测试运行的 id 时，是这次运行自己的事件：`state.running` 表示开始，`state.<状态>` 表示结束时的状态，`a2a.status` 是协作里的一条消息（`data` 是 A2A 的 `TaskStatusUpdateEvent`，`metadata.from` / `metadata.to` 是发送方和接收方，`""` 表示用户）。其余事件属于协作中的某一轮，`task` 是轮次的 id，`agent` 是跑这一轮的 agent：`blocked` 表示这一轮在等写权限（`data` 里说明在等谁），`state.running` 表示开始，`text` 是模型写出的文字（每条一条消息），`tool` 是 agent 调用的工具，`tool.result` 是工具返回的结果（`data` 的格式见 harness），`state.succeeded` / `state.failed` / `state.cancelled` 表示结束，其余是 agent 上报的其他进度。

### 人类行为记录

人在 Agent 行为追踪和 Knowledge Control Plane 上的观察、调查与干预，由前端作为事件发到 `/api/trace/events`，事件契约见 [oversight](../oversight/)：

```json
{ "id": "ev-1", "actor": "person-1", "run": "run-1", "plane": "kcp", "kind": "corrected",
  "target": { "kind": "node", "id": "N2", "version": 7 },
  "context": [{ "kind": "diff", "id": "CR-5" }, { "kind": "evidence", "id": "E2" }],
  "reason": { "stated": true, "text": "两家同名企业" },
  "result": { "kind": "correction", "id": "CR-9" }, "at": "2026-12-22T01:00:00Z" }
```

记录是异步的：不符合契约的事件返回 400，其余一律 202，不等保存。同一个 `id` 重复发送只记一次。保存不了的事件（排队满了、存储出错、服务正在停止）不会让发送方失败，而是计入 `/api/trace/health`；用正式纠正记录对账可以找出漏记的纠正。服务停止时先把排队的事件存完。`trace.db` 打不开时（损坏、无权限等）服务照常启动，只是探针什么都不存：事件仍返回 202 并计为丢失，`/api/trace/health` 的 `unavailable` 写明原因，读事件返回 503。

### 语义面板

Knowledge Control Plane（#12）是人看语义层的面板，代码在 [oversight/kcp](../oversight/)，这里只是它的 HTTP 入口。它只读知识库，唯一的写入是纠正，经 Knowledge Runtime 的纠正契约提交（`Runtime.Correct`）。语义对象按 Knowledge Runtime 保存的样子返回，所以 `/api/kcp` 的字段名是 Go 的写法（`ID`、`Kind`、`State`……），和其他接口的 snake_case 不同。

每次读取都读一个语义版本：不带 `version` 是最新版本，带上就是那个版本当时的样子，返回里的 `Version` 写明读的是哪个。没提交过的版本返回 404。

纠正的请求体：

```json
{ "Person": "auditor", "Key": "8b0c…", "Type": "consolidation", "Target": { "Kind": "node", "ID": "N3" },
  "Revokes": "", "Base": 59, "Reason": "不是同一家", "Evidence": ["E2"],
  "Ops": [{ "Verb": "unmerge node", "Op": { "Node": "N3" } }] }
```

`Base` 是人看到的版本，`Key` 是幂等键：同一个键再发一次返回第一次的结果，换了内容返回 409。被记录下来的纠正一律返回 200 和回执，生效、无变化、被拒还是冲突，看回执里请求的 `Status`、`Conflicted` 和 `Result`，纠正记录里也有。没能记录的（没写人、操作不认识或字段不对）返回 400。

纠正只接受 `Content-Type: application/json`（否则 415），浏览器带了 `Origin` 时必须是受信任的来源（否则 403）：本机（`localhost` 和回环地址，任意端口），或者用 `-origin` 指定的来源。别的网站不能借人的浏览器以人的名义提交纠正，把自己的域名解析到本机（DNS rebinding）也不行。

`knowledge.db` 打不开时服务照常启动，只是语义面板不可用：`/api/kcp/...` 返回 503 并写明原因。

### Task Board

Task Board（#42）是人交外部测试任务、看每道题状态和分数的看板，代码在 [entry/taskboard](../entry/)，这里只是它的 HTTP 入口；人用的页面是前端的 `/taskboard`（[frontend/src/features/taskboard](../../frontend/src/features/taskboard/)）。

- **提交**：请求体是一个 zip，里面是一个 Harbor 任务或一个 dataset，可以套在一个目录里（压缩一个目录得到的就是这样）。看板先下载任务列出的数据、逐题校验，全部通过才登记；有一题不过就整份拒绝（400），逐题写明原因。
- **大小限制**：zip 最多 256 MiB（超出返回 413），解压后最多 1 GiB、10 万个条目（超出返回 400）。任务按 url 下载的数据不算在内。
- **跨站防护**：提交只接受 `Content-Type: application/zip`（否则 415）。浏览器带了 `Origin` 时，必须是受信任的来源（否则 403），和纠正一样。别的网站不经浏览器询问发不出 zip，所以不能借人的浏览器替人交任务。
- **字段名**：按 Task Board 的记录返回，是 snake_case。
- **转交**：服务带着 Evaluation 启动时（见下文“Evaluation”），看板按交来的顺序一题一题交给它，`evaluation` 为 true；没带时，`evaluation` 为 false，交来的题一直是「已登记」。看板中途停止转交（比如记录写不进去，原因记在服务日志里）时，`evaluation` 也变回 false。服务绑定监听地址之后才开始转交：端口被占用、起不来时，一道题也不会交出去。
- **打不开时**：`taskboard/` 打不开（比如被同名文件占了、某份记录坏了）时，服务照常启动，只是看板不可用，`/api/taskboard/...` 返回 503 并写明原因；带着 Evaluation 启动时则不启动，因为没有看板可以转交。

### 语义面板助理

助理是专门为面板前的人服务的 agent：人基于图谱问问题，就像问一个同事。它不属于任何组装，和 factory 隔离：服务自己用 Claude Code（经 API 接入 `-assistant-credential` 的端点和 `-assistant-model` 的模型，不用订阅）运行它。它能做的就是人在面板上能做的：只给它面板的工具（`oversight/kcp/tools`，由服务自己的可执行文件以 `kcp-tools -knowledge <知识库>` 启动的 MCP 服务），不给它执行命令、读写文件这些自带工具（harness 的 `ExclusiveTools`）。它读语义层、拟纠正；拟好的纠正作为提议交给人，人在纠正对话框里检查、提交才生效，经助理提议的纠正在人类行为记录里带上这段对话的 ID。

问题带着人在面板上看的东西（读的版本、图谱的中心或范围、选中的对象）。每段对话属于一个人，问答和 agent 的会话都保存在数据目录里，服务重启后接着用；同一段对话一次只答一个问题。开始对话、提问、停下和纠正一样，只接受 JSON 和受信任的来源。

### 错误

错误统一返回 `{"error": "..."}`：

| 状态码 | 含义 |
|---|---|
| 400 | 请求格式不对：JSON 有误、出现未知字段、缺少名字、片段名不合法、人类行为事件不符合契约、workspace 不是存在的目录的绝对路径、指定的 agent 实例不存在、协作没有入口又没有指定实例；向 Task Board 交的任务被拒绝（不是 zip、没有登记人、不是完整的 Harbor 任务、解压后太大） |
| 404 | 找不到 |
| 403 | 纠正或提交来自别的来源 |
| 413 | 向 Task Board 交的 zip 超过 256 MiB |
| 415 | 纠正不是 JSON，提交不是 zip |
| 503 | 依赖的存储打不开：人类行为记录、语义面板、助理、Task Board 各自写明原因；读 Evaluation 的语义层超过 4 秒 |
| 409 | 修改或重复发布已发布的组装；删除有测试运行正在进行的组装；取消已结束的测试运行；删除还在运行的测试运行；纠正用了另一个纠正的幂等键；助理还在答上一个问题 |
| 422 | 组装没有就绪，另外返回 `"problems": [...]` 列出全部问题 |

### Evaluation

看板把题交给 Evaluation（[evaluation](../evaluation/)）：Task Agents 回答，题目带 verifier 的由 harbor 判分。一题一次 Evaluation：

- **三个空间都是已发布的组装**，按命名约定读出每个实例做什么：
  - **Task Agents**（[agents/taskagents](../agents/taskagents/)）：协作的入口接收每一轮；问语义层的实例名字是 `asker` 或以 `asker-` 开头，至少一个；别的成员组装里怎么写就怎么跑。
  - **Worker 运行组**（[agents/workers](../agents/workers/)）：协作的入口接收每道派来的题，同时有 `-worker-groups` 组。
  - **Semantic Agents**（[agents/semanticagents](../agents/semanticagents/) 的 `Conventional`）：入口是 `knowledge-runner` 实例，变更请求交给 `knowledge-runtime` 实例，话题按约定排。
  - Task Agents 和 Worker 运行组的组装里不能有由运行空间提供的实例（`knowledge-runner`、`knowledge-runtime`），它们只属于 Semantic Agents。
- **工具按空间挂**，组装里不写：
  - Worker 的每个实例：任务包 `taskpack`（`host taskpack-tools`，授权这道题的全部数据源，查询次数记在这次 Evaluation 的目录里）；
  - Semantic Agents 的每个成员：语义层 `semantic`（`host semantic-tools`，读这份提交的知识库）和任务包 `taskpack`；
  - Task Agents 的问数实例：每次提问时给 `knowledge`（`host knowledge-tools`，固定在这次决定的语义版本上）。
- **同一份提交的题共用一个知识库**：`evaluations/<提交>/knowledge.db`，前一题组织出来的语义层后一题接着用；每次 Evaluation 在 `evaluations/<提交>/<Evaluation ID>/` 下有各空间的工作区和对话、事件记录 `events.jsonl` 和结果 `result.json`。
- **组装每题都再检查一次就绪**：服务运行期间凭证被删掉的话，这道题以失败结束并写明原因，不会带着空凭证去跑。
- **预算**取真模型运行里够用的值（这些运行的经验记在蓝图里）：Semantic Run 3 层、60 轮、30 分钟、2000 万 token；Task Agents 每次决定最多问 20 次语义层，最多 3 轮。
- **记忆**：交回给看板的记忆是这一题 Task Agents 经历的（`taskagents.Result.Memory`），不写判分结果，下一题仍是盲测。

### 观察 Evaluation

每次 Evaluation 的 `events.jsonl` 是它的记录（事件契约见 [oversight/agenttrace](../oversight/agenttrace/)），人从这里只读地看它的三个空间做了什么。观察不阻塞、不改变、不写入 Evaluation 的任何东西。

- **每条事件说明是谁的**：`evaluation`（Evaluation ID）、`space`（`task-agents`、`workers`、`semantic`）、`collaboration`（协作 ID，由 runner 给出）、`round` 和 `agent`（轮次 ID 和跑这一轮的实例），加上 `seq`（这份记录里的序号，写入时按顺序给出）、`kind`、`data`、`time`（只供显示，不用来排序）。来源说不出的就留空：回答过程自己的事件没有空间，协作自己的事件没有轮次。
- **Task Agents 的业务事实**单独上报，种类以 `taskagents.` 开头：`decided`（这一轮的决定）、`building` / `built`（首次构建）、`dispatched`、`reported`、`returned`（退回，同一运行组再做）、`accepted`、`dropped`、`failed`；`data` 是 `{"round", "task", "worker", "collaboration", "detail"}`，`collaboration` 是这件事出自哪次协作（汇报出自 Worker 运行组的协作，决定和复核结论出自 Task Agents 的协作，由来源给出；代码不经空间直接退回的没有）。它们本身不属于任何协作，和协作里的 A2A 消息分开；摘要里每道题列在 `tasks`（带它涉及的各次协作），没有题的（决定、首次构建）按轮列在 `stages`。
- **回答过程的首尾**：`answer.started` 和 `answer.ended`（失败时 `data` 是原因）。
- **状态分三层**：轮次的状态在事件里；Task Agents 每道题的处置在业务事实里；Evaluation 的状态以 Task Board 为准（`state`、`reason`）。回答结束后还要判分，判分可能失败，所以记录完整不等于 Evaluation 成功。
- **记录的状态**（`record.state`）：`live` 正在写；`complete` 读到了 `answer.ended`；`incomplete` 读到的不全，`problem` 写明原因（某行被截断或损坏、没有写到回答结束、写盘失败）；`none` 还没有记录（看板说还没结束），或这次回答没有留下记录；`unreadable` 文件读不出来。
- **只认看板登记的 Evaluation**：`{id}` 必须是看板某道题的 Evaluation ID，路径由看板的记录决定，别的一律 404。
- **SSE**：每条事件带 `id: <序号>`。断线后浏览器会带 `Last-Event-ID` 重连，也可以用 `?after=<序号>`，只补发这之后的事件；超过已有事件数的序号返回 400，但记录不完整（比如写盘失败，文件里比当初推送的少）时直接发结尾，说明记录不完整。正在写的记录先补发已有的再实时推送；写完的从文件读。看板说没结束但记录还没建好时，流会等记录出现。流打开时先发一行注释 `: open`，让代理马上转发响应头。最后发 `event: end`，`data` 是此刻记录的状态（同上面的 `record`）。旧记录里没有序号的事件按行号补上，没有空间和协作的就留空，不猜。

前端从 Task Board 的「查看过程」进入独立的 [Evaluation 观察页](../../frontend/src/features/evaluations/)，按来源展示三个空间、协作、轮次与任务事实；用最后连续接收的序号续接，在记录流结束后仍读取看板状态直到判分终态。该页只读，纠正与权限隔离不在 #50 PR B。

### Evaluation 的语义面板

`/api/evaluations/{id}/kcp`（#64）让人看一次 Evaluation 的语义层，边跑边看、跑完再看都行，不用换启动参数或重启；界面是前端的 `/evaluations/<Evaluation ID>/kcp`，从观察页的「查看语义产出」进入，用「查看过程」回去。`/api/kcp` 照旧只看 `-knowledge` 指定的库（默认 `knowledge.db`），两边互不相通。

- **库由看板的登记定位**：`{id}` 必须是看板某道题的 Evaluation ID，它属于哪份提交、库在哪里都由看板的记录决定，请求里不带路径；没登记的 ID 一律 404。这只是定位，不是用户鉴权：能访问这个服务的人都能看。
- **只读，什么都不建**：每次请求用 `sqlite.OpenReadOnly` 打开、读完就关，不建库、不迁移。不接受纠正，没有助理。
- **没有就说没有**，不拿别的库顶替。`layer` 是 `none`（库还没建立）、`empty`（库建好了，还没有语义版本）、`ready`、`unreadable`（读不出来，`problem` 写明原因；服务在提交中途崩溃留下的库要先由写入方打开一次、完成回滚才能读，这里不替它改）；库还没建立时，各个读取接口返回 404。`going` 说明这份提交还有题没结束，语义层还可能变。
- **两个版本分开说**：`version` 是这份提交的语义层现在的版本，同一提交的其他题也会推进它，不能当作这道题的产出；`answer_read` 是这道题作出回答时读的版本，取自它的 `result.json`，0 表示那时语义层还是空的，`null` 表示没有记录可查（还没回答、没答出来或结果缺失）。哪些变化出自哪道题，这里不推断。
- **不挡 Evaluation 写入**：读的时候提交要等它读完，提交最多等 5 秒，所以一次请求最多读 4 秒，超时返回 503。

## 测试

```sh
go test -skip E2E ./...     # 用假的 agent 验证全部接口和流程
go test -run E2EDraft -v .  # 用真实的 pi 走一遍：草稿 → 测试运行 → 发布，读取 backend/.env
FUWALLS_HARBOR=harbor go test -run '^TestE2ETaskBoardEvaluates$' -v -timeout 150m .
                            # 真模型走一遍 Evaluation：提示词取 blueprint/sediment/prompts，经接口建好、发布三份组装，
                            # 带着它们重启服务，交一道 DABstep 题，看板上看到它被回答、判分；
                            # 读取 backend/.env 的 CC_* 和 CODEX_*，需要 Docker；服务的数据留在 .runs/<测试>/<时间>/
```

观察页的独立 Edge 浏览器回归（先构建 frontend）见 [测试说明](../../frontend/src/features/evaluations/README.md)：脚本化延迟判分、脚本化断网恢复、脚本化 host 重启、脚本化的观察页与语义面板往返、真模型浏览器验收各一条命令。

组装编辑器的 Edge 浏览器回归（先在 `frontend` 下 `npm run build`，不调用模型）：从零排出带两种空间实例、五类任务的 Semantic Agents 组装，保存、重开、发布、复制后经 API 读回比对，用 Evaluation 的启动检查验证合约定和缺话题两种情况；不合法的组装发布不了；普通组装照常编辑、脚本化测试运行和发布。

```sh
FUWALLS_BROWSER=1 go test -run '^TestE2EAssemblyEditorBrowser$' -v -timeout 4m .
```

测试运行结果页的 Edge 浏览器回归（同样先构建 frontend，不调用模型）：成功、失败、超时、取消的测试运行在结束时、重新打开页面后和重启 host 后都读得到状态、用时、回答或错误和运行过程，可以切换历史、逐条删除；语义面板的逐行差异照常显示。

```sh
FUWALLS_BROWSER=1 go test -run '^TestE2ETestRunResultsBrowser$' -v -timeout 4m .
```
