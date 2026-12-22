# oversight

人类监控域（蓝图里的 Agent 行为追踪、Knowledge Control Plane、人类行为记录层）的后端代码。目前只有人类行为记录层。

## Human Behavior Trace（#15）

[trace](trace/) 是一个探针：记录人在两个控制平面上怎么观察、调查和干预，不干扰它们。Producer 从这里提取可复用的经验。

- **统一的事件契约**：两个控制平面（`agent-trace`、`kcp`）用同一种 `Event`：事件 ID、操作者、评估运行、控制平面、行为类型、操作对象（带版本）、操作时在看的记录（Trace、Run、Diff、Evidence 等）、理由、正式结果、时间。
- **行为类型**：观察（`observed`）、调查（`investigated`）、结果纠正（`corrected`）、补充规则（`rule-added`）、撤销（`revoked`）。只有后三种是反馈（`Kind.Feedback`），必须指向它产生的正式记录（Knowledge Runtime 的纠正记录，或运行纠正的记录）；观察和调查不产生正式记录，也不表示认可。
- **理由不推断**：人说了理由才记 `Said(text)`，没说就是 `Unknown`，契约不接受「没说却有内容」的理由。
- **引用而不复制**：事件只用稳定 ID 引用 Agent Runtime Trace、Semantic Diff、纠正记录和证据，不复制它们的内容。纠正是否生效、是否被撤销，以纠正记录为准；纠正的生效和审计不依赖探针。
- **不阻塞、可观测**：`Recorder` 收下事件立即返回，后台写入 `Store`；同一个事件 ID 只存一次，同 ID 不同内容的被拒。排队满了、存储出错、记录器已停止，都不会让记录方失败，而是计入 `Health`（并列出最近的丢失）。`Unrecorded` 用正式记录对账，找出探针漏记的结果（正式记录带版本时按版本比对）。存储打不开时，记录器接在 `Unavailable` 上：什么都不存，每个事件都计为丢失，使用它的服务照常运行。
- **存储**：[trace/sqlite](trace/sqlite/) 把事件存在 SQLite 里，按发生时间（同时发生的按收到顺序）读取，可按操作者、运行、控制平面、行为类型、对象、正式结果筛选。

HTTP 入口在 [host](../host/)（`/api/trace/...`）。

## 测试

```bash
go test ./...
```
