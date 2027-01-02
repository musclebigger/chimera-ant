<div align="center">
  <img src="assets/banner.svg" alt="chimera-ant" width="100%"/>
</div>

<div align="center">

[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)](backend/)
[![Node.js](https://img.shields.io/badge/Node.js-20+-339933?logo=node.js&logoColor=white)](blueprint/)
[![A2A](https://img.shields.io/badge/Protocol-A2A-ffe600?labelColor=111)](backend/components/collaboration/)
[![Blueprint](https://img.shields.io/badge/架构图-blueprint-ffe600?labelColor=111)](blueprint/)

</div>

<br/>

**chimera-ant** 是一套多 Agent 评测与知识构建系统。外部测试任务包携带自己的执行环境（数据源、查询接口、计算配额），组装出的 Agent 在其中并发产出候选节点与证据，经验收后写入语义知识层，由人在回路中观测与纠正，最终封装为可移植的 Skills。

架构全貌与任务推演可在 [blueprint](blueprint/) 中交互查看。

---

## 目录结构

```
chimera-ant/
├── backend/            Go 后端（多模块 workspace）
│   ├── host/           HTTP 服务层
│   ├── agents/         Agent Runtime 域
│   │   ├── runner/     运行层
│   │   ├── semanticagents/  Semantic Agents 空间
│   │   ├── taskagents/  Task Agents 空间
│   │   └── workers/    Worker 运行组
│   ├── knowledge/      Knowledge Runtime 域
│   ├── entry/          外部测试任务域（外部测试任务包、Task Board）
│   ├── evaluation/     Evaluation 域（判分）
│   ├── oversight/      人类监控域（Agent 行为追踪、Human Behavior Trace、Knowledge Control Plane）
│   └── components/     组件管理域
│       ├── factory/    组装层
│       ├── collaboration/    以下是互不依赖的基础组件
│       ├── harness/
│       ├── prompt/
│       ├── permission/
│       └── workspace/
├── blueprint/          三维架构图 + 任务沙盘（React + Three.js）
└── frontend/           前端应用
```

## 后端架构

Go 后端按蓝图的域分目录：`agents` 是 Agent Runtime 域，`knowledge` 是 Knowledge Runtime 域，`entry` 是外部测试任务域，`evaluation` 是 Evaluation 域，`oversight` 是人类监控域，`components` 是组件管理域，`host` 是 HTTP 服务。代码分四层，每层是独立的 Go module，由 `backend/go.work` 串起来。

| 目录 | 职责 | 依赖 |
|---|---|---|
| [host](backend/host/) | HTTP 服务：草稿、测试运行、发布、部署；人类行为事件、语义面板和 Task Board 的入口；给 agent 的工具服务 | runner、factory、knowledge、entry、oversight、全部 components |
| [agents/runner](backend/agents/runner/) | 运行：协调 Unit 每一轮执行；写冲突排队，支持取消与超时 | factory、collaboration、permission |
| [agents/semanticagents](backend/agents/semanticagents/) | Semantic Agents 空间：为 Knowledge Runner 运行语义空间（总线入口） | runner、factory、collaboration、harness、knowledge |
| [agents/taskagents](backend/agents/taskagents/) | Task Agents 空间：按版本问语义层、决定回答或派发、逐份验收 Worker 的工作，第 2 轮前等首次构建；问数的只读知识工具（MCP） | runner、factory、harness、knowledge、entry、MCP 官方 Go SDK |
| [agents/workers](backend/agents/workers/) | Worker 运行组：一个运行组一次做一题，用任务包的查询接口，按 Node Contract 交回候选节点和工作总结，先校验再交给验收；验收通过后写入自己的 Work | taskagents、runner、factory、knowledge、entry |
| [knowledge](backend/knowledge/) | Knowledge Runtime 域：语义知识、知识产出与 Knowledge Runner | 仅标准库 |
| [entry](backend/entry/) | 外部测试任务域：外部测试任务包（一个 Harbor 任务），带来任务类型、数据源与字段字典、按任务授权的只读查询接口（MCP）、计算配额、任务参数、题目和判分的 verifier；Task Board，登记 Harbor 任务和 dataset，按顺序转交给 Evaluation，记下每道题的状态和分数 | MCP 官方 Go SDK、SQLite 驱动、TOML 解析 |
| [evaluation](backend/evaluation/) | Evaluation 域：Task Agents 回答之后，用任务自带的 verifier 按 Harbor 的方式在 Docker 里判分 | entry；判分时调用 harbor 命令 |
| [oversight](backend/oversight/) | 人类监控域：Agent 行为追踪（Evaluation 过程的只读实时观测和回放）；Human Behavior Trace，记录人在两个控制平面上的观察与干预；Knowledge Control Plane，人看语义层、纠正语义的面板 | knowledge、SQLite 驱动 |
| [components/factory](backend/components/factory/) | 组装：将各 component 组装成可运行的 Agent Unit | collaboration、harness、permission、prompt、workspace |
| [components/collaboration](backend/components/collaboration/) | 协作：按协作风格（消息、接力、群聊、总线）逐轮配合；A2A 消息模型 | A2A 官方 Go SDK |
| [components/harness](backend/components/harness/) | harness 管理：统一接口、适配器、实例注册表 | 仅标准库 |
| [components/prompt](backend/components/prompt/) | system prompt 管理：片段加载与按序拼接 | 仅标准库 |
| [components/permission](backend/components/permission/) | 权限：运行时可读写路径与可联系对象（能力模型） | 仅标准库 |
| [components/workspace](backend/components/workspace/) | 工作空间：agent 运行的执行环境 | 仅标准库 |

基础组件之间互不依赖，只在 factory 里组装到一起。host 是唯一认识具体 agent 类型（Claude Code、Codex、pi）的地方。服务运行时的数据（凭证、prompt 片段、组装配置）放在数据目录里，不进版本库，见 [host](backend/host/)。

## 快速开始

**后端**（需要 Go 1.26+）：

```sh
cd backend/host
go run .
```

**架构图**（需要 Node.js 20+）：

```sh
cd blueprint
npm ci
npm run dev
```

**前端**（需要 Node.js 20+）：

```sh
cd frontend
npm ci
npm run dev
```

## 新增 component

1. 建目录 `backend/components/<名字>/`，在里面执行 `go mod init <名字>`；
2. 在 `backend/go.work` 的 `use` 里加上 `./components/<名字>`，并在 `replace` 里加上 `<名字> v0.0.0 => ./components/<名字>`；
3. 在 `backend/components/factory/go.mod` 里 `require <名字> v0.0.0`，由 factory 组装。component 之间不要互相依赖。

## 测试

对每个 module 分别执行：

```sh
cd backend/components/collaboration && go test ./...
cd backend/components/factory && go test ./...
cd backend/agents/runner && go test -skip E2E ./...
cd backend/agents/semanticagents && go test ./...
cd backend/agents/taskagents && go test ./...
cd backend/agents/workers && go test ./...
cd backend/knowledge && go test ./...
cd backend/entry && go test -skip E2E ./...
cd backend/evaluation && go test ./...
cd backend/oversight && go test ./...
cd backend/host && go test -skip E2E ./...
```
