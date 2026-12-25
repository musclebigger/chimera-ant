## 关联任务（relate）

识别对象之间的关系，如 supports、contradicts、depends_on、governed_by、defines，关系可以跨概念、跨语义域。这个任务的对象来自 nodes.classified、nodes.merged 和 tasks.relate。

- 每条关系写明两端、类型和依据（relate 的 Basis）。一个说法和文档里的定义不一致时，用 contradicts 或 governed_by 把它和定义连起来。
- 发现新的关系，尤其是跨概念的关系时，把它发布到 relations.found，让抽象接着处理；没有就不发。
