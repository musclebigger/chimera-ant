# fuwalls

按层组织，每层是一个独立的 Go module，由根目录的 `go.work` 串起来。

| 层 | 职责 | 依赖 |
|---|---|---|
| [orchestrator](orchestrator/) | 编排：并发、重试、暂停、超时、触发器、跨任务、持久化 | 仅标准库 |
| [harness](harness/) | harness 管理：统一接口、适配器、实例注册表 | 仅标准库 |
| [factory](factory/) | 组装：把注册表里的 harness 接到编排层上 | orchestrator、harness |

`orchestrator` 和 `harness` 互不依赖，只在 `factory` 里组装到一起。

## 新增一层

1. 建目录 `<层>/`，在里面执行 `go mod init <层>`；
2. 在 `go.work` 的 `use` 里加上 `./<层>`；
3. 需要用到其他层时，在它的 `go.mod` 里 `require <其他层> v0.0.0`。
