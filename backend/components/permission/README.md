# permission

权限层：判断 agent 在**运行时**能做什么。能读写 workspace 和其他 agent 数仓的哪些路径，能把活委派给谁、能委派多少、委派链能有多深。它只负责描述和判断，真正执行限制由调用方负责。只依赖 Go 标准库，不知道 agent、workspace、数仓和调度的存在。

它只管 agent 的运行时行为，不管组装者的配置（有哪些 agent、绑定什么 prompt、并发多少）。

## 模型：能力（capability），不是 ACL

权限记在**主体**上：每个 agent 实例有一份策略，写明它能做什么。而不是记在资源上，由每个目录列出谁能访问。原因是：

- 任务和子任务是运行时才产生的，给新主体发一份能力清单，比去改一批资源上的权限表自然得多；
- 委派就是把自己的能力转交出去，**只能缩小、不能扩大**；
- 委派权、子任务数量、委派深度这类限制，本来就是主体的属性。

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
    DelegateTo:  []string{"reviewer"}, // 只能委派给 reviewer
    MaxChildren: 5,                    // 一个任务最多委派 5 个子任务，0 表示不限
    MaxDepth:    2,                    // 委派链深度上限，0 表示不限
}
```

- **默认拒绝**：没有授权的路径不可见，没有列出的 agent 不能委派。
- **按目录继承**：授权一个路径，等于授权它下面的所有内容。多条授权重叠时取最强的那条。
- 路径用 `/` 分隔，相对于它所在的那棵树的根目录，`.` 表示根目录；越出这棵树的路径会被拒绝。`Files` 的树是 workspace，`Warehouses` 的树是所有数仓，路径的第一段就是数仓名。

## 数仓

数仓是 agent 自己的数据空间（一个命名空间），agent 在里面自由建库。`Warehouses` 和 `Files` 用同一套 `Grants`：

- `Read`：能看到、能查询；`Write`：还能建库、删库、写数据。有写权限就能在别人的数仓里建库，不需要别的权限级别。
- `Warehouses` 只写**别人的**数仓。agent 自己的数仓是组装时绑定的，属于它的身份，不写在策略里，也不随委派衰减（见 factory）。
- 授权 `.` 等于授权所有数仓，调用方应该拒绝。
- 数仓的并发写由存储本身（SQLite 的锁和事务）处理，不进入 `Leases`。

## 委派时的权限衰减

- `Intersect(a, b)`：两边都给了的权限。子任务的实际权限 = 它自己实例的策略 ∩ 委派方交下来的范围。
- `Covers(sub)`：判断委派方要交出去的范围是否都在它自己的权限之内，超出就是越权。

## 写权限互斥

`Leases` 记录正在运行的任务持有的权限：**两个正在运行、且互不相关的任务，不能同时写重叠的路径**。冲突时 `Acquire` 返回 `*ConflictError`，列出所有冲突的占用者（它匹配 `ErrConflict`）；调用方据此决定是让任务等待还是失败。读权限之间不冲突。

唯一的例外是委派链：子任务可以在祖先任务持有的写范围内写，因为权限就是祖先交下来的；祖先负责不去碰已经委派出去的部分。`Related` 判断两个任务是否在同一条委派链上。

## 错误

- `ErrDenied`：不允许这个动作。
- `ErrConflict`：和别的正在运行的任务的写权限冲突，具体占用者见 `*ConflictError`。
