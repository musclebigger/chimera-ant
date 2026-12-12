# fuwalls

## backend

Go 后端分四层：底层是互不依赖的 **components**；**factory** 把它们组装成一个能运行 agent 的 Unit；**runner** 把 Unit 放到编排层上调度运行；最上层的 **host** 是后端服务，按存储的配置调用 factory 和 runner，提供组装的草稿、测试运行和发布。每一层都是独立的 Go module，由 `backend/go.work` 串起来。

```
backend/
├── go.work
├── host/               后端服务
├── runner/             运行层
├── factory/            组装层
└── components/
    ├── collaboration/
    ├── orchestrator/
    ├── harness/
    ├── prompt/
    ├── permission/
    └── workspace/
```

| 目录 | 职责 | 依赖 |
|---|---|---|
| [host](backend/host/) | 后端服务：组装的草稿、测试运行、发布，HTTP 接口 | runner、factory、全部 components |
| [runner](backend/runner/) | 运行：把组装好的 Unit 放到编排层上调度，协作的每一轮是一个子任务，写权限互斥 | factory、orchestrator、collaboration、harness、permission |
| [factory](backend/factory/) | 组装：把各个 component 组装成一个能运行 agent 的 Unit，不管调度 | collaboration、harness、permission、prompt、workspace |
| [components/collaboration](backend/components/collaboration/) | 协作：agent 之间按协作风格（消息、接力、群聊、总线）一轮轮配合，直到回答用户；A2A 消息模型 | A2A 官方 Go SDK |
| [components/orchestrator](backend/components/orchestrator/) | 编排：并发、准入排队、重试、暂停、超时、触发器、跨任务、持久化 | 仅标准库 |
| [components/harness](backend/components/harness/) | harness 管理：统一接口、适配器、实例注册表 | 仅标准库 |
| [components/prompt](backend/components/prompt/) | system prompt 管理：片段加载与按序拼接 | 仅标准库 |
| [components/permission](backend/components/permission/) | 权限：agent 运行时能读写哪些路径、能联系谁（能力模型） | 仅标准库 |
| [components/workspace](backend/components/workspace/) | 工作空间：agent 运行的执行环境 | 仅标准库 |

components 之间互不依赖：除编排层外都在 factory 里组装到一起，编排层由 runner 接入。host 是唯一认识具体 agent 类型（Claude Code、Codex、pi）的地方。

服务运行时的数据（凭证、prompt 片段、组装）放在数据目录里，不进版本库，见 [host](backend/host/)。

## 新增一个 component

1. 建目录 `backend/components/<名字>/`，在里面执行 `go mod init <名字>`；
2. 在 `backend/go.work` 的 `use` 里加上 `./components/<名字>`，并在 `replace` 里加上 `<名字> v0.0.0 => ./components/<名字>`；
3. 在用到它的那一层（组装相关的是 factory，调度相关的是 runner）的 `go.mod` 里 `require <名字> v0.0.0`。component 之间不要互相依赖。

## 测试

对每个 module 分别执行，例如：

```sh
cd backend/components/orchestrator && go test ./...
cd backend/components/collaboration && go test ./...
cd backend/factory && go test ./...
cd backend/runner && go test -skip E2E ./...
cd backend/host && go test -skip E2E ./...
```
