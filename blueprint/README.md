# fuwalls blueprint

```powershell
cd blueprint
npm ci
npm run dev
```

左侧是 Three.js 立体架构空间，支持旋转、缩放、平移、俯视与聚焦。右侧用起点、动作和终点表达架构关系，支持按对象、关系类型和方向过滤。选择一条关系可在空间里高亮它的两个端点和方向。没有 WebGL 时仍可使用完整的关系浏览器。

架构只在这里维护，不依赖任何外部图。对象、域、坐标和每条关系的端点、方向与标记都定义在 `src/map.js`；关系指向不存在的端点时，加载即报错。

## 架构约定

- 动作不占位置：「组装 Agents」是组件管理到所组装对象的关系上的 action 标记；人对运行和语义的纠正（correct action）也是动作。选中单个对象时，面板列出它的 action、linked 和 comes from。
- 域：人类监控域（Agent 行为追踪、Knowledge Control Plane、人类行为记录层）、外部测试任务域、组件管理、Evaluation（含 Agent Runtime 与 Knowledge Runtime 两个域）、封装产出域（Producer 与人工决定）。
- 分组也可以作为关系端点，关系对组内每个对象都成立。例如 Task Agents 派发给整个 Worker 运行组，由它选择合适的运行组。
- 任务隔离派发，一个 Worker 一题，并发执行。派发和汇报是双向的：每个 Worker 做完就单独向 Task Agents 汇报工作总结，Task Agents 逐份验收，通过一份，那个 Worker 就写入自己的产出位置，不等其他 Worker；不够只退回那一份补做。
- 外部测试任务包带来执行环境（数据源目录与字段字典、查询接口、弹性计算配额、访问权限、任务参数），组装出的 Agent 不内置这些。
- 语义组织层由一种组装出的 Semantic Agent 承担：分类、归并、关联、抽象是任务类型，随派发的任务契约而定。第 1 轮所有 Worker 都完成本轮任务、都验收写入（含返工）后，它先构建一次语义层；Task Agents 进入第 2 轮前要等这次构建完成，才能开始问数；之后转为旁路，定时或新增节点达到阈值时才整理。
- 语义知识包含 Semantic Domain、Ontology、Semantic Index、Node、Relation、Evidence。Ontology 不预置：首次构建时由 Semantic Agents 依据首轮产出起草并直接生效，之后随 Skills 带入。
- 人在回路中观测，不做审批关口，发现问题时才干预；Knowledge Control Plane 只管语义，任务只归 Task Agents 组管理。人在语义层面板上能看到每条语义对应知识产出层的哪些字段，作为 evidence。人类行为记录层以探针方式记录这些干预，不干扰它们。
- 组件管理列出 Task Agents 和 Semantic Agents 组装时的必填参数。

## 任务沙盘

右上角「任务样例」打开任务沙盘：任务卡片可查看任务详情，Run 按当前架构逐步推演任务怎么流转，架构空间同步点亮每一步经过的关系。样例与步骤定义在 `src/tasks.js`，每一步都必须对应架构里已有的关系，否则加载时报错。沙盘只是推演，不调用真实模型，样例中的公司与数据均为虚构。
