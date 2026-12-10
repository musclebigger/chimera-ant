# workspace

工作空间层：一套组装好的编排里，所有 agent 共享同一个 workspace；**每次 agent 运行都在 workspace 上打开一个自己的执行环境**。执行环境只暴露给定的挂载（哪些路径、是否只读），以 workspace 为工作目录运行命令，并且有一块私有的临时空间，存放这次运行自己的文件（配置、prompt 文件等），运行结束后删除。只依赖 Go 标准库，不知道 agent 和权限的存在。

## 接口

```go
type Workspace interface {
    Open(ctx context.Context, mounts []Mount) (Env, error)
}

type Env interface {
    Run(ctx, bin, args, env, stdin) (stdout, error) // 在环境里执行命令，取消 ctx 会结束它及其所有子进程
    Path(name) string                                // 私有临时文件在命令眼里的位置
    WriteFile(name, data) error
    ReadFile(name) ([]byte, error)
    Close() error                                    // 释放环境，删除临时空间
}
```

挂载能被执行到多严格，由具体实现决定。

## 已有的实现

| 包 | 说明 |
|---|---|
| `workspace/local` | 宿主机上的一个目录。**不隔离、不强制执行挂载**：命令直接在宿主机上以当前用户身份运行，能访问当前用户能访问的一切。挂载路径会被校验，可写挂载不存在时会被创建。只用于开发和测试，不能用来约束不可信的 agent。 |

需要真正隔离时，再增加一个强制执行挂载的实现，比如 Linux 上的 bubblewrap、容器，或者 Windows 上按账户划分的 NTFS ACL。其他层都不用改。
