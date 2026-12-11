# Agent 协作方式：基于 A2A 的设计讨论

> 状态：讨论中，未开始实现。本文记录到目前为止的问题分析、已确定的方向和待确认的问题。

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

A2A（Agent2Agent，由 Google 发起，现在由 Linux Foundation 维护）是 agent 之间的通信协议。MCP 解决的是 agent 怎么调用工具，A2A 解决的是 agent 怎么和另一个 agent 打交道。它的核心概念和现有结构基本能一一对上，可以替代自己设计的消息格式和 `harness.Delegator`：

| A2A 概念 | 含义 | 在我们系统里对应的东西 |
|---|---|---|
| Agent Card | agent 的自我描述：能力、技能、接口地址 | 从 spec 的实例定义生成（角色 prompt、技能、policy） |
| Task + 生命周期 | submitted / working / **input-required** / completed / failed / canceled | 和 orchestrator 的 Task 状态基本一致 |
| Message / Part | 消息由文本、文件、结构化数据几种 part 组成 | agent 之间的消息 |
| Artifact | 任务产出 | worker 的输出、改动的文件 |
| contextId | 把多个任务归到同一段协作里 | 一次协作；配合 CLI 的会话续接保持上下文 |
| SSE 流 / 推送通知 | 实时进度、异步回调 | 现有的事件流 |

**其中最关键的是 `input-required`**。agent 做到一半可以说"我需要更多信息"，任务暂停在那里；对方补充一条消息后，在同一个 task 上接着做。reviewer 打回、writer 追问、supervisor 补充要求，在协议层面都是同一种动作，这就是循环的协议基础。

**A2A 不负责的部分：**

- **协作拓扑**：A2A 只定义"A 怎么和 B 说话"，不定义谁能和谁说话、谁来负责、什么时候结束。这些仍然在 factory 里定义。
- **pub/sub**：A2A 是点对点的请求和响应，没有 topic 订阅。Bus 形态需要在 A2A 之上另做一层，具体做法等做 bus 时再定，比如监听共享数仓的变化（文件修改时间或 `PRAGMA data_version`）。
- **CLI agent 本身不会说 A2A**：claude、codex、pi 都不是 A2A server，需要由 host 代为接入（见第 4 节）。

## 4. 架构

```
          ┌──────────── factory：定义协作拓扑 + 谁能和谁通信 ────────────┐
  agent ──工具通道 (MCP / CLI shim)──► host 网关 ──┬─► A2A：发消息、交接、等待
 (CLI)                                             └─► 鉴权：运行令牌 → task → 组装 → 权限
                        数仓不走网关，以挂载的方式直接进入执行环境（见《数仓设计讨论》）
                        每个 A2A task 对应一个 orchestrator task（调度、取消、持久化都复用）
```

### 4.1 工具通道

这是现在最缺的基础设施：agent 在运行过程中没办法和系统交互。

- 每次运行，host 发一个**运行令牌**（绑定 task id），附带网关地址，一起交给 harness。
- `harness.Request` 新增一个字段，描述"要挂给 agent 的工具服务"，每种适配器用自己的方式挂上去：claude 用 `--mcp-config`，codex 用 config 里的 `mcp_servers`。
- pi 是否支持 MCP 还需要确认。兜底方案是在执行环境里放一个小的 CLI shim（比如 `fw send …`），通过 bash 调用。所有 agent 都有 bash，所以这条路一定走得通。
- codex 在 read-only sandbox 下可能不允许访问网络，需要实测。
- 网关只认令牌，所有权限都在 Go 这边检查，agent 拿不到超出 policy 的能力。

**MCP 是通道，A2A 是协议**：agent 调用的 MCP 工具，内部就是一个 A2A 客户端。同一进程内直接使用 A2A 的数据模型，不走 HTTP；以后需要和外部系统互通时，再给每个实例暴露 Agent Card 和 A2A 接口。

### 4.2 agent 可用的工具

每种协作形态开放其中一部分：

| 工具 | 语义 |
|---|---|
| `agents()` | 我能联系谁，返回对方的 Agent Card |
| `send(to, message)` | 发起一个 A2A task，或者给 `input-required` 状态的 task 补充一条消息 |
| `await(task)` | 等待结果。等待期间把并发名额让出去（编排层已经支持） |
| `handoff(to, message)` | swarm 形态：把控制权交给对方，自己这一轮结束 |
| `ask(message)` | 把自己的 task 置为 `input-required`，等待对方回复 |
| `finish(result)` | 结束，产出 artifact |

### 4.3 在 spec 中定义协作拓扑

```json
"collaboration": {
  "pattern": "supervisor",
  "entry": "lead",
  "links": { "lead": ["writer", "reviewer"] },
  "budget": { "max_tasks": 40, "max_depth": 3, "max_parallel": 3, "timeout": "1h" }
}
```

- `pattern`：`supervisor` / `swarm` / `bus`。
- `links`：谁能联系谁，取代现有的 `policy.delegate_to`。
  - supervisor：星形，worker 只能 `finish` 或 `ask` 回上级；
  - swarm：允许的交接路径，同一时刻只有一个 agent 处于激活状态；
  - bus：改用订阅关系来表达，唤醒机制待定。
- `budget`：兜底，防止无限循环。

### 4.4 循环从哪里来

- **任务内部**：`ask` 让 task 进入 `input-required`，对方用 `send` 补充消息，task 接着做；
- **supervisor**：主控反复 `send` 和 `await`，形成多轮派活；
- **swarm**：交接形成环；
- 以上全部受 `budget` 约束。

### 4.5 上下文延续

同一个 A2A task 补充消息后再次运行时，harness 需要能续接会话（claude `--resume` 等）：

- harness 接口支持会话 ID；
- claudecode 去掉 `--no-session-persistence`；
- 会话 ID 记在 task 的 Meta 里，随 task 一起持久化。

## 5. 各层改动

| 层 | 改动 |
|---|---|
| orchestrator | 不改 |
| permission | 通信权限（由 `DelegateTo` 推广而来） |
| harness | Request 增加工具服务描述和会话 ID；每个适配器负责挂工具、续接会话 |
| factory | 校验协作拓扑；A2A task 到 orchestrator task 的映射；签发运行令牌和鉴权；`harness.Delegator` 退役，或改成 A2A 的薄封装 |
| host | 工具网关（MCP 和 shim 的 HTTP 接口）；spec 增加 `collaboration`；就绪检查扩展；测试运行的入口改为 `entry` |

## 6. 建议的实施顺序

1. **工具通道**：令牌、网关、三种 harness 各自挂工具，先用一个最简单的工具打通链路。
2. **A2A 核心**：数据模型、task 映射、supervisor 形态加 `ask` 循环，同时支持续接会话。
3. **swarm**（交接）。
4. **bus**（唤醒机制待定）。
5. 对外暴露 A2A 接口（有需要时再做）。

## 7. 待确认

1. 协作形态的优先级：是否先做 supervisor 和 swarm，bus 放在后面？
2. A2A 的实现：现在各个 module 只依赖标准库。是自己实现一个最小的 A2A 子集（JSON-RPC 加 SSE），还是引入官方的 Go SDK？
3. 工具通道：MCP 为主、CLI shim 兜底，还是统一用 CLI shim？这取决于 pi 是否支持 MCP、codex sandbox 能否访问网络的实测结果。
4. 被调用的 agent 运行时，用的是它自己的权限，还是会被调用方的权限衰减？数仓那边已经确定：自己的命名空间不衰减，别人授权的部分衰减（《数仓设计讨论》3.4 节）。文件权限和通信权限是否也按"自己的身份不衰减、别人交下来的衰减"处理，需要在这里一起定。
5. `harness.Delegator` 是直接退役，还是保留为 A2A 之上的一层封装？

## 8. 已否决的方向

- **在 factory 里定义固定的流程图**（步骤 + route + 循环条件）：表达能力不够，本质上仍然是由外部驱动的流程，不是 agent 之间的协作。
- **先做一个 Node 中间层，由主控 agent 和用户聊天**：先不做，先把 agent 之间的协作方式做好。
