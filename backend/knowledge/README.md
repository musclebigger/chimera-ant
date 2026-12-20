# knowledge

Knowledge Runtime 域（蓝图对象 9）：语义知识层、知识产出层，以及在它们之上做语义组织的 Knowledge Runner。整个域是一个 Go module，域里每个组件是一个包。

包按组件和依赖划分：语义对象是大家都引用的类型；Knowledge Runtime 只依赖存储；Knowledge Runner 只依赖它自己声明的接口，不依赖 agent 的东西，跑语义空间的那一侧在 [agents](../agents/) 域里实现这些接口。每个包里一个领域对象一个文件，对象带着自己的状态和改变状态的方法，非法的状态迁移被拒绝；状态是存下来的数据，重启后加载出来接着走。

## 组件

| 包 | 组件 | 蓝图 | issue | 状态 |
|---|---|---|---|---|
| [runner](runner/) | Knowledge Runner：一次 Semantic Run 的递归控制与退出；首次构建、旁路整理的触发；运行事实 | issue 提议，放在 Knowledge Runtime 一侧 | #8 #9 #10 #19 | 包说明；#8 开发中 |
| [semantic](semantic/) | 语义知识层：Domain、Ontology 与 Concept、Index、Node 与统一实体标识、Relation、Evidence、未解决事项；确定性校验 | 对象 42 | #3 #4 #5 #6 #7 | 包说明 |
| [production](production/) | 知识产出层：每个 Worker 的产出位置，只接受验收通过的写入 | 对象 45、29、28 | #5 | 包说明 |
| [runtime](runtime/) | Knowledge Runtime 容器：原子提交与 Diff、变更请求与纠正记录、语义版本、读取、待组织集合、追溯；存储接口，SQLite 实现在 [runtime/sqlite](runtime/sqlite/) | 对象 9 | #7 #10 #11 #13 #14 #18 | 包说明 |

每个包现在只有包说明（`doc.go`），写明它是什么、包含哪些对象；对象做到对应的 issue 时再写。存储用 SQLite：[runtime/sqlite](runtime/sqlite/) 实现 `runtime` 的存储接口，用纯 Go 的驱动 modernc.org/sqlite，不需要 cgo。

## 依赖

```
runner  ──声明接口──▶  由 runtime、agents/semantic 实现
runtime ──▶ semantic、production、存储接口 ◀── runtime/sqlite 实现
```

`knowledge` 不引用 `agents` 和 `components`；host 把它们接起来。

## 测试

```sh
cd backend/knowledge && go test ./...
```
