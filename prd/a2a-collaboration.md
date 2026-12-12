# Agent 协作方式：基于 A2A 的设计讨论

> 状态：已实现（2026-12-12）：七种协作类型（单 agent、主控、层级、接力、群聊、总线、自定义）和四种运行机制、追问循环、续接会话、新建组装的向导、测试运行和前端的对话展示。"用户回答追问"还没有做（见第 7 节）。本文记录问题分析、设计、实现中的决定和剩下的问题。

## 1. 问题

测试中发现：现在组装出来的 agent 只能"按顺序跑一遍就结束"，形成不了循环。

一次测试运行的完整路径：

```
startTestRun → Submit 一个 task 到某个实例 → bridge.Run → claude -p（一次性）→ 输出 → task succeeded → engine.Shutdown
```

原因：

- **spec 里没有"协作"的概念**：`host/spec.go` 只描述了 workspace 和若干个 agent 实例（类型、模型、prompt、权限），没写它们之间怎么配合、什么时候算完成。
- **每个 agent 只跑一次**：claudecode、codex、pi 都是 `-p` 这种非交互模式，跑一次、返回一次就结束。claudecode 还带着 `--no-session-persistence`，没法续接会话。
- **委派其实没有接通**：factory 里实现了 `harness.Delegator`，但三个 harness 适配器都没用到它，CLI 里也调不到它。就算接通了，它也只是"调用一次、等结果返回"的树形结构，没有回环。

根本原因是缺少一个**agent 之间的通信方式**。现在只有两种关系：外部调用 agent 一次，以及调用后等结果返回的树形委派。没有通信方式，就不可能形成任何协作形态，自然也就没有循环。

## 2. 几种主流的协作形态

| 形态 | 结构 | 循环怎么产生 | 典型实现 | 主要问题 |
|---|---|---|---|---|
| **Super agent / Supervisor** | 星形：一个主控，worker 当作它的工具来用 | 主控反复"派活 → 看结果 → 再派" | LangGraph supervisor、orchestrator-worker、CrewAI hierarchical | 主控是瓶颈，上下文会越来越长；worker 之间不能直接沟通 |
| **Swarm / Handoff** | 点对点：同一时刻只有一个 agent 持有控制权，通过 handoff 交给别人 | A→B→A 来回交接 | OpenAI Swarm / Agents SDK handoffs、LangGraph swarm | 容易无休止地来回推，需要限制交接路径和次数 |
| **Bus / Blackboard** | 去中心化：agent 订阅 topic，往总线上发布消息，收到相关消息就被唤醒 | 发布和订阅形成环 | actor 模型、AutoGen Core pub/sub、blackboard 系统 | 难以判断什么时候算结束，消息可能风暴式增长，调试困难 |
| Group chat | 共享一个对话，由选择器决定下一个发言的 agent | 轮流发言 | AutoGen GroupChat | 本质上是 Bus 加一个中心调度器 |

这三种形态都可以看成"**agent 之间通过消息交互，再对通信加上不同的约束**"：

- Supervisor 是星形拓扑：worker 只能回复主控；
- Swarm 是点对点交接加一个"令牌"：同一时刻只有一个 agent 处于激活状态；
- Bus 是按 topic 订阅，没有限制。

所以 factory 需要定义的是：**agent 列表 + 通信拓扑 + 结束条件 + 预算**。"工作形态"就是这几项配置的组合。

## 3. 为什么用 A2A

A2A（Agent2Agent，由 Google 发起，现在由 Linux Foundation 维护）是 agent 之间的通信协议，规定两个 agent 端点之间怎么交换任务和消息。它的核心概念和现有结构基本能一一对上，可以替代自己设计的消息格式和 `harness.Delegator`：

| A2A 概念 | 含义 | 在我们系统里对应的东西 |
|---|---|---|
| Agent Card | agent 的自我描述：能力、技能、接口地址 | 从 spec 的实例定义生成（角色 prompt、技能、policy） |
| Task + 生命周期 | submitted / working / **input-required** / completed / failed / canceled | 一个 A2A task 跨越该实例的若干轮运行 |
| Message / Part | 消息由文本、文件、结构化数据几种 part 组成 | agent 之间的消息 |
| Artifact | 任务产出 | worker 的输出、改动的文件 |
| contextId | 把多个任务归到同一段协作里 | 一次协作；配合 CLI 的会话续接保持上下文 |
| SSE 流 / 推送通知 | 实时进度、异步回调 | 现有的事件流 |

**其中最关键的是 `input-required`**。agent 做到一半可以说"我需要更多信息"，任务暂停在那里；对方补充一条消息后，在同一个 task 上接着做。reviewer 打回、writer 追问、supervisor 补充要求，在协议层面都是同一种动作，这就是循环的协议基础。

**A2A 不负责的部分：**

- **协作拓扑**：A2A 只定义"A 怎么和 B 说话"，不定义谁能和谁说话、谁来负责、什么时候结束。这些仍然在 factory 里定义。
- **pub/sub**：A2A 是点对点的请求和响应，没有 topic 订阅。Bus 形态需要在 A2A 之上另做一层，具体做法等做 bus 时再定，比如监听共享数仓的变化（文件修改时间或 `PRAGMA data_version`）。
- **CLI agent 本身不会说 A2A**：claude、codex、pi 都是跑一次就退出的命令行进程，不是 A2A server。由系统（factory）代表它们说 A2A（见第 4 节）。

## 4. 架构：系统代表 agent 说 A2A，agent 只负责跑完一轮

A2A 既不是工具，也不是 MCP。agent 不需要在运行中调用任何东西：

- **factory 把每个实例当作一个 A2A agent**。它收到一个 task（或一条补充消息），就跑一轮 CLI。
- **agent 每一轮正常结束**，用最终回复的结尾说明这一轮的结果（第 4.2 节）。
- **factory 按联系人路由**：把结果转成 A2A 消息，交给下一个该运行的实例；对方回复后，续接原来的会话，唤醒等待的一方。
- **循环来自 factory 的反复调度**，而不是 agent 在运行中途发消息、原地等待。

```
  协作任务（orchestrator task，factory.Collaborate）
      │  用户的输入 ──► 实例 lead ──跑一轮 CLI──► 结尾：<send to="writer">…</send>
      ▲                                                        │
      └──── 解析结尾、检查联系人、路由、续接会话 ◄─────────────┘
  每一轮是协作任务的一个子任务（调度、重试、写权限互斥、取消都复用编排层）
  数仓以挂载的方式直接进入执行环境（见《数仓设计讨论》）
```

和"给 agent 挂工具"的方案相比，这样做的好处：

- agent 侧什么都不用挂：不需要 MCP、CLI shim、运行令牌、网关，三种 harness 也不用各自适配挂载方式；
- 不涉及 codex 沙箱能否访问网络的问题；
- A2A 就是系统和各实例之间的协议本身，不是藏在工具后面的实现细节。

代价是 agent 不能在一轮运行的中途等别人回复，必须先结束这一轮，回复到了再续接。这和 A2A 的 `input-required` 语义一致：先停下，等对方补充后再继续。

### 4.1 agent 知道什么

每一轮的 system prompt 最后追加一段协作说明（在绑定的 prompt 和数仓说明之后）：

- 它是谁，任务来自用户或别的 agent，最终回复交还给派活的一方；
- 怎么结束回复（第 4.2 节）；
- 能联系谁：每个联系人的名字和介绍（实例的 `description`，相当于 A2A 的 Agent Card）。没有联系人的实例只看到"完成"和"追问"两种结尾。

收到的消息也带着来源：别的 agent 派的活是 `<message from="名字">…</message>`，转交来的是 `<handoff from="名字">…</handoff>`，回复是 `<reply from="名字" status="completed|input-required|failed">…</reply>`。用户的消息原样交给 agent，所以单个 agent 的用法和以前一样。

### 4.2 一轮运行的结果

agent 用标签结束回复，标签只说明结果类型和收件人，就像邮件的收件人栏：系统是代码，需要知道往哪里送。标签里写什么由 agent 决定，原样转给对方，不做解读。

| 结尾 | A2A 上的含义 | 系统怎么处理 |
|---|---|---|
| 纯文本，或 `<done>…</done>` | task 完成（completed） | 交还给派活的一方 |
| `<ask>…</ask>` | task 进入 `input-required` | 把问题交给派活的一方；对方的回答接着这个 task 和这段会话继续 |
| 一个或多个 `<send to="名字">…</send>` | 发起若干个 A2A task，或者回答某个 `input-required` 的 task | 检查后分发（并行）；所有回复到齐后，续接本实例的会话，把回复按发送方排好一起交给它 |
| `<handoff to="名字">…</handoff>` | 把 task 转交给对方 | 本实例这一轮结束，对方接着做；结果直接交给原来派活的一方 |
| `<next to="名字">…</next>`（群聊主持人） | 发起一个"交出发言权"的 task | 该成员听到自己上次发言以来大家说的话，它的回复就是它的发言，task 完成；主持人再听到这次发言 |
| 一个或多个 `<publish topic="话题">…</publish>`（总线） | 每个订阅者收到一个投递 task | 整波结束后按发布者排序投递，订阅者在下一波被唤醒 |

哪些结尾能用，取决于协作的运行机制和 agent 的角色（见 4.3）。

- 用了标签之后，标签外的文字不会转交；没有任何标签的回复整个当作完成。
- 等待期间没有任何 CLI 进程在跑，自然不占并发名额。
- 这一轮作废、agent 收到 `<error>…</error>` 说明原因再跑一轮的情况：标签没闭合、看起来像标签却没按格式写、没写收件人或话题、结尾混用、用了当前机制或角色不允许的结尾、联系了不在联系人里的实例、给自己发消息、一次给同一个实例发两条、对方还在做你上次派的活时又给它发消息、把任务转交回派活的一方、转交给正在为同一个派活方干活的实例、发布到不存在或不允许发布的话题。作废的轮次计入轮次上限。
- 一轮失败（编排层重试之后仍然失败），作为 failed 回复交给派活的一方，由它决定怎么办；入口实例失败，协作就失败。

### 4.3 协作类型和运行机制

协作类型是组装的**第一层规则**：新建组装时先选类型，再在类型的规则里建实例和结构，实例之间谁能联系谁由结构推出来，不单独配置。spec 里是 `collaboration` 块：

```json
"collaboration": { "type": "hierarchy", "entry": "lead", "parents": { "manager": "lead", "worker": "manager" } }
```

| 类型 | 结构 | 运行机制（collaboration 组件的 `Style`） |
|---|---|---|
| 单 agent `solo` | 唯一的实例 | `Messages`，没有联系人 |
| 主控 `supervisor` | 主控 = `entry`，其余是 worker | `Messages`，主控联系所有 worker |
| 层级 `hierarchy` | 树根 = `entry`，`parents` | `Messages`，上级联系直接下属 |
| 接力 `swarm` | `entry`、`links` | `Handoffs`：只能转交，同一时刻一个 agent 干活 |
| 群聊 `group_chat` | 主持人 = `entry`，其余是成员 | `GroupChat` |
| 总线 `bus` | `entry`、`topics`（发布者、订阅者） | `Bus` |
| 自定义 `custom` | `links`，`entry` 可选 | `Messages`，联系人 = `links` |

- 每种类型的规则由 host 的就绪检查执行（比如层级必须是以入口为根的一棵树、接力从入口出发要能到达每个实例、总线的入口必须能发布、其他实例都要订阅），前端在类型卡片、向导和"协作方式"卡片上把同样的规则写出来。规则清单见 host 的 README。
- collaboration 组件只认四种运行机制，不认类型：类型是给人用的配置模型，机制是运行时的语义。
- 联系人仍然是 `permission.Policy.Contacts`，只是由 host 按结构算出来；回复派活的一方不需要授权。
- 预算只有 `max_rounds`：一次协作里所有 agent 加起来最多运行几轮（默认 50）。总时长用协作任务的超时限制，并行度用编排层的并发上限。

**群聊**：所有 agent 共享一段对话。主持人先拿到用户的请求，每轮用 `<next>` 把发言权交给一个成员，可以同时对大家说一句话（比如给这个成员的问题）；成员听到自己上次发言以来大家说的话（用户的请求是 `<request>`，别人的发言是 `<message from=…>`），回复纯文本，就是它的发言；主持人再听到这次发言，决定下一个谁说，或者完成、回答用户。成员失败时，主持人听到 `<failed from=…>`。

**总线**：入口拿到用户的请求，用 `<publish>` 往话题上发布；订阅者被唤醒，收到 `<event topic=… from=…>`，可以再发布、或者完成。按**波次**推进：一波里被唤醒的 agent 同时运行，这一波发布的内容等整波结束后再按发布者排序投递，所以每个 agent 收到什么不取决于谁先跑完，暂停后重跑也能得到同样的波次；发布者收不到自己发布的内容。一波什么都没投递出去时，入口收到 `<idle>`，由它收尾、回答用户（或者再发布）。

### 4.4 循环从哪里来

- **任务内部**：worker `ask`，问题交给上级；上级用 `send` 回答，worker 接着这个 task 和这段会话做；
- **supervisor**：主控每一轮 `send` 派活，回复到齐后续接主控，主控再决定派活还是完成；
- **swarm**：交接形成环；
- **群聊**：主持人和成员轮流发言，直到主持人回答用户；
- **总线**：发布和订阅形成环，一波接一波，直到入口在空闲时回答用户；
- 互相帮忙：worker 也可以联系派活给它的 lead（如果在联系人里），lead 会在一段独立的会话里接这个新 task；
- 以上全部受 `max_rounds` 约束。

### 4.5 上下文延续

会话按"谁为谁干活"划分：同一个实例为同一个派活方干的所有活，都接着同一段会话，所以 writer 被打回修改时记得自己的初稿；为不同派活方干活的会话互相独立。群聊和总线里，每个 agent 一段会话。

- harness 的 `Request.Conversation` 选择丢弃、保留或续接会话。会话保存在这次运行的私有空间里，三种 CLI 都已实测能续接：Claude Code 用 `CLAUDE_CONFIG_DIR` + `--continue`，Codex 用私有的 `CODEX_HOME` + `codex exec resume --last`，pi 用 `--session-dir` + `--continue`。
- workspace 的 `Setup.Home` 让私有空间在运行之间保留下来；测试运行把会话放在临时目录里，结束后和副本一起删除。
- Codex 的 `exec resume` 不接受 `--sandbox` 和 `--add-dir`，所以沙箱模式和可写目录改为写在每次运行生成的 config.toml 里（`sandbox_mode`、`sandbox_workspace_write.writable_roots`），首轮和续接都一样。

### 4.6 暂停、重启和事件

- 每一轮的 orchestrator task ID 由协作任务的 ID、派活方、实例和轮次序号确定。协作任务暂停后恢复、或者引擎带着 Store 重启后再次运行时，用同样的 ID 提交，已经存在的轮次直接接上、不会重跑；整个协作的状态从这些轮次的结果里重建出来。
- 取消协作或超时，会取消正在进行的轮次；暂停和关闭引擎不取消，以便接上。
- 每当一个 A2A task 的状态变化，协作任务就发出一个 `a2a.status` 事件，数据是 A2A 的 `TaskStatusUpdateEvent`：状态消息是带来这次变化的消息，`metadata.from` / `to` 是发送方和接收方。前端测试运行页的"对话"就是由这些事件拼出来的。重建时已经发生的消息会再报告一遍，消息 ID 不变，前端按 ID 去重。

## 5. 各层改动（已完成）

| 层 | 改动 |
|---|---|
| orchestrator | 不改：每一轮是协作任务的一个普通子任务 |
| permission | `Policy.Contacts` 和 `CheckContact` 取代 `DelegateTo`、`MaxChildren`、`MaxDepth`；随委派一起去掉的还有 `Intersect`、`Covers`、`AccessTo` 和写权限租约里的祖先链 |
| workspace | `Open` 改收 `Setup{Mounts, Home}`，`Home` 让私有空间在运行之间保留；`local.Workspace.Homes` 是保存它们的目录 |
| harness | `Request.Conversation`（丢弃 / 保留 / 续接）；三个适配器各自实现续接；`Delegator` 和 `FileAccess` 退役 |
| collaboration（新组件） | `Team{Style, Contacts, Descriptions, Topics, MaxRounds}` 和 `Team.Run`；协作的公共部分（`collaboration.go`：轮次、会话、预算、事件）和每种机制的调度（`messaging.go`、`groupchat.go`、`bus.go`）；结尾的解析（`reply.go`）；协作说明（`Team.Guide`）。一轮怎么跑由调用方通过 `Rounds` 接口提供，所以它不依赖编排层、harness、workspace 和权限，只依赖 A2A 官方 Go SDK |
| factory | `Collaborate`；用编排层的子任务实现 `collaboration.Rounds`，把会话接到 workspace 的 Home 上；用策略里的联系人、`Descriptions`、`Style`、`Topics`、`MaxRounds` 组成团队；委派（`delegator.go`）退役 |
| host | spec 增加 `collaboration`（类型和结构，规则在 `collaboration.go`）、`max_rounds` 和实例的 `description`；联系人和运行机制由结构推出；实例名不能含 `"`、`<`、`>`；测试运行改为一次协作，默认交给入口，会话放在临时目录里 |
| 前端 | 新建组装改为三步向导（基本信息 → 协作类型 → 实例和结构）；配置页顶部的"协作方式"卡片显示类型、规则、结构编辑和结构一览，可以更换类型；实例卡片显示角色，联系人只读；"协作轮次上限"；测试运行默认交给入口；"对话"标签页（总线消息带话题），入口在追问时标出"在等你回答" |

## 6. 验证

- 单元测试（假 agent）：单个 agent 回答用户、supervisor 派活和打回修改、追问后接着同一个 task 继续、交接并回到原来的会话、只能转交的接力、agent 之间互相帮忙、入口追问用户、各种作废的结尾、worker 失败交给上级、入口失败、轮次上限、取消会取消轮次、暂停后恢复接上正在进行的轮次而不重跑、system prompt 的拼接顺序；群聊的发言顺序、每个成员听到的内容、主持人的作废结尾和成员失败；总线的波次投递顺序（与谁先跑完无关）、空闲时唤醒入口、不允许的发布和追问；不合法的协作配置。结尾的解析单独测试。
- 端到端（真实 CLI，`backend/factory`）：claude、codex、pi 各自记住上一轮给的暗号，证明续接会话可用；三者分别作为消息风格的 lead、群聊的主持人、总线的入口，都能按协作说明从另一个 agent 那里拿到信息，再用它回答用户。
- host：每种类型的合法结构和各种违规的就绪检查；联系人和运行机制的推导；测试运行默认交给入口，没有入口时必须指定；事件流里有协作消息和轮次的事件。
- 前端：类型目录、各种结构的生成和编辑、改名和删除实例时结构跟着变、角色和联系人的推导（vitest），以及在浏览器里走一遍向导和测试运行。

## 7. 待确认

1. **用户回答追问**：入口实例向用户追问时，测试运行现在就结束了，`output` 是问题。要让用户接着回答，测试运行需要在追问时保持副本和会话，增加一个"回复"接口，协作接着这个 A2A task 继续。
2. 已定：总线的唤醒机制是 `<publish>` 加波次推进，空闲时唤醒入口收尾（见 4.3）；群聊由主持人用 `<next>` 指定下一个发言者。
3. 已定：直接 import 官方 Go SDK `github.com/a2aproject/a2a-go/v2`（v2.9.0）。现阶段只用它的数据模型和任务状态；对外暴露 A2A 接口时复用它的服务端。只有 factory 依赖它；为了让 Go 在有外部依赖时也能解析本仓库互相引用的 module，`backend/go.work` 增加了 `replace`。
4. 已定：协作中每个实例都用**自己的**策略运行，不管是谁派的活，没有"交下来的权限"，也就没有衰减。数仓也一样：自己的数仓加上策略授权的别人的数仓。
5. 已定：结尾的格式见第 4.2 节。

## 8. 已否决的方向

- **在 factory 里定义固定的流程图**（步骤 + route + 循环条件）：表达能力不够，本质上仍然是由外部驱动的流程，不是 agent 之间的协作。
- **先做一个 Node 中间层，由主控 agent 和用户聊天**：先不做，先把 agent 之间的协作方式做好。
- **给 agent 挂工具（MCP / CLI shim），由 agent 在运行中途调用 A2A**：把 A2A 降成了工具背后的实现细节；需要运行令牌、网关、三种 harness 各自挂载，还受 codex 沙箱网络的限制。改为由系统说 A2A，agent 每轮结束时声明结果。
- **不设协作类型、只靠联系人拼出形态**（实现第一版时的做法）：配置没有前置规则，前端看不出规则，用户只能自己勾联系人去拼。改为类型是第一层规则，见 4.3。
- **总线消息一到就投递**：投递顺序取决于谁先跑完，暂停后重跑会得到不同的结果。改为按波次投递。
- **保留 `harness.Delegator`**：没有适配器用到它，和协作是两套重叠的机制。
- **协作代码放在 factory 里**（第一版的做法）：协作是一套独立的协议和状态机，真正依赖其他层的只有"跑一轮"这一点。放在 factory 里让组装层变成了协作的实现，改为独立的 collaboration 组件，factory 只做接线。
