# fuwalls blueprint

```powershell
cd blueprint
npm ci
npm run dev
```

左侧是 Three.js 立体架构空间，支持旋转、缩放、平移、俯视与聚焦。右侧用起点、动作和终点表达原图关系，支持按对象、关系类型和方向过滤。选择一条关系可在空间里高亮它的两个端点和方向。没有 WebGL 时仍可使用完整的关系浏览器。

`architecture.drawio` 保存原图。原图中标为 `action:` 的框是动作而非对象，不在空间里单独占位：进出它的连线合并为一条带 action 标记的关系（如「组件管理 —组装 Agents→ Worker group 1」），连线标签含 action 的（correct action）同样标为动作。标为 `probe` 的虚线是探针：人类行为记录层只记录人在 Agent 行为追踪和 Knowledge Control Plane 上的观察与纠正，不干扰它们；这三者同属人类监控域。Evaluation 也是一个域，包含 Agent Runtime、Knowledge Runtime 两个域。Producer 和人工决定在它之外，同属封装产出域：运行记录从 Evaluation、人类行为记录从人类监控域流入。外部测试任务和 Task Board 同属外部测试任务域。原图用虚线框圈出的分组（worker agents groups）也可以作为关系端点：Task Agents 派发给整个 Worker 运行组，由它选择合适的运行组，关系对组内每个对象都成立。语义组织层由一种组装出的 Semantic Agent 承担（Worker 运行组承担 Production 任务）：分类、归并、关联、抽象是任务类型，随派发的任务契约而定，不是固定的 Agent 结构。知识产出层提交候选节点给它，它把组织结果写回语义知识，语义知识的 Index 状态再按事件和阈值创建这四类任务，直到满足终止条件。语义知识对象包含 Semantic Domain、Ontology、Semantic Index、Node、Relation、Evidence。选中单个对象时，面板列出它的 action、linked 和 comes from。空间坐标、关系含义和模块归属定义在 `src/map.js`，关系的端点和方向直接从原图 XML 读取。
