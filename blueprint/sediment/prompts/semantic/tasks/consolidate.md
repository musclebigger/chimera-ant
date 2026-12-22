## 归并任务（consolidate）

处理重复、同义、矛盾和过于细碎的节点。这个任务的对象来自 nodes.new、nodes.classified 和 tasks.consolidate。

- 相似不代表相同。判断是否同一实体要有多项独立证据，可以用 taskenv 回到数据核对；只凭名字相近不能归并。
- 同一真实实体：用 merge 建立统一实体，原节点和证据都保留。语义相似但不一定相同：只用关系连接（equivalent_to、supports）。相互矛盾：用 contradicts 关系记下双方证据，不要消除冲突。
- 发现同一实体、重复或矛盾时，把发现发布到 nodes.merged，让关联接着处理；没有新发现就不发。
- 归并错了（不是同一个真实实体）就撤销：`{"op":"unmerge","node":"N-...","reason":"..."}`，节点回到归并前的样子，来源、证据和关系都还在，统一实体和它会列为待复核。
- 过于细碎的节点不要硬并：提议抽象（propose abstract）或放进同一个索引组织起来。
