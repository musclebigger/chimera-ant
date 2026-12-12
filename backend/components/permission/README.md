# permission

权限层：判断 agent 在**运行时**能做什么。能读写 workspace 和其他 agent 数仓的哪些路径，能给哪些 agent 发消息。它只负责描述和判断，真正执行限制由调用方负责。只依赖 Go 标准库，不知道 agent、workspace、数仓和调度的存在。

它只管 agent 的运行时行为，不管组装者的配置（有哪些 agent、绑定什么 prompt、并发多少）。

## 模型：能力（capability），不是 ACL

权限记在**主体**上：每个 agent 实例有一份策略，写明它能做什么。而不是记在资源上，由每个目录列出谁能访问。原因是：

- agent 之间的协作是运行时才发生的，"我能联系谁、能碰哪些路径"本来就是主体的属性；
- 新增一个 agent 时，只需要给它一份策略，不用去改一批资源上的权限表。

## 策略

```go
permission.Policy{
    Files: permission.Grants{
        {Path: ".",   Access: permission.Read},   // 整个 workspace 可读
        {Path: "src", Access: permission.Write},  // src 及其下面可写
    },
    Warehouses: permission.Grants{
        {Path: "writer-wh", Access: permission.Read}, // 可以读 writer 的数仓
    },
    Contacts: []string{"writer", "reviewer"}, // 可以给 writer 和 reviewer 发消息
}
```

- **默认拒绝**：没有授权的路径不可见，没有列出的 agent 不能联系。
- **按目录继承**：授权一个路径，等于授权它下面的所有内容。多条授权重叠时取最强的那条。
- 路径用 `/` 分隔，相对于它所在的那棵树的根目录，`.` 表示根目录；越出这棵树的路径会被拒绝。`Files` 的树是 workspace，`Warehouses` 的树是所有数仓，路径的第一段就是数仓名。

## 联系人

`Contacts` 列出这个 agent 能主动发消息的对象：派活、回答对方的追问、把手上的活交接给对方。`CheckContact(to)` 判断能不能联系 `to`，不能时返回匹配 `ErrDenied` 的错误。

回复不需要授权：agent 总能把结果交还给、或者向它追问给它派活的那一方。

协作中每个 agent 都用**自己的**策略运行，不会因为是谁派的活而改变。没有"交下来的权限"，所以也不需要衰减。

## 数仓

数仓是 agent 自己的数据空间（一个命名空间），agent 在里面自由建库。`Warehouses` 和 `Files` 用同一套 `Grants`：

- `Read`：能看到、能查询；`Write`：还能建库、删库、写数据。有写权限就能在别人的数仓里建库，不需要别的权限级别。
- `Warehouses` 只写**别人的**数仓。agent 自己的数仓是组装时绑定的，属于它的身份，不写在策略里（见 factory）。
- 授权 `.` 等于授权所有数仓，调用方应该拒绝。
- 数仓的并发写由存储本身（SQLite 的锁和事务）处理，不进入 `Leases`。

## 写权限互斥

`Leases` 记录正在运行的任务持有的权限：**两个正在运行的任务，不能同时写重叠的路径**。冲突时 `Acquire` 返回 `*ConflictError`，列出所有冲突的占用者（它匹配 `ErrConflict`）；调用方据此决定是让任务等待还是失败。读权限之间不冲突。

## 错误

- `ErrDenied`：不允许这个动作。
- `ErrConflict`：和别的正在运行的任务的写权限冲突，具体占用者见 `*ConflictError`。
