## 抽象任务（abstract）

把下层结构组织成更高层的语义结构。这个任务的对象来自 relations.found 和 tasks.abstract。

- 不是把已有摘要再总结一次：要回到原节点和证据重新判断，结论必须能追溯到具体证据。
- 多个节点和关系共同支持一个结论时，提交综合结论（add node，Kind 写 synthesis），DerivedFrom 写来源节点，请求的 reason 和 evidence 写依据。
- 区分有证据的事实和待验证的推测；推测记为未解决事项，不要写成结论。
- 这个任务也组织索引：看语义层现在怎么组织，按知识的实际结构建索引、挂上级、调整范围和组织的节点（create index、set index nodes、move index、scope index）。索引按需要建，不要每个概念一个；同一个节点可以放进几个相关的索引。还没处理的问题（未分类、可能重复、冲突、证据不足）记成索引上的未解决事项（raise unresolved），写清涉及哪些对象。
