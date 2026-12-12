# orchestrator

运行层自己的调度引擎（`runner/orchestrator`）：一个与具体 harness 无关的自动化编排框架，只依赖 Go 标准库，不认识 agent、组装和协作。runner 用它运行组装好的 Unit，见 [runner](../)。

框架只管任务**怎么被调度**：并发上限、优先级队列、带退避的重试、暂停/恢复/取消、截止时间到了之后的收尾（settling）、触发器、跨任务编排，以及可选的持久化。任务**具体干什么**全部交给 `Harness`；任务**能不能开始**（除了并发名额以外的资源）交给可选的 `Admission`。这是框架仅有的两个插点。框架不解析任务的载荷，也不自带任何 harness、admission 或 store 实现。

## 接入一个 harness

```go
type Harness interface {
    Run(ctx context.Context, run Run) (Outcome, error)
}
```

实现 `Run` 并遵守 `ctx` 就够了：

```go
h := orchestrator.HarnessFunc(func(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
    // run.Input 是任务载荷，run.Attempt 是第几次尝试，run.Emit 用来上报进度
    out, err := myAgent.Do(ctx, run.Input)
    if err != nil {
        return orchestrator.Outcome{}, err // 可重试；用 %w 包一层 ErrPermanent 则不重试
    }
    return orchestrator.Succeeded(out), nil
})

e, _ := orchestrator.New(h, orchestrator.WithConcurrency(8), orchestrator.WithMaxAttempts(3))
e.Start(ctx)
id, _ := e.Submit(orchestrator.Task{Input: []byte("..."), Timeout: 10 * time.Minute})
snap, _ := e.Wait(ctx, id)
e.Shutdown(ctx)
```

### Harness 的约定

| 情况 | 框架的处理 |
|---|---|
| 返回 `nil` 错误且 `State == StateSucceeded` | 任务成功。即使同时来了控制请求，已经做完的结果也不会丢 |
| 返回非 nil 错误 | 可重试，除非错误包了 `ErrPermanent` |
| `Outcome.Retryable == true` | 可重试 |
| 其它失败 | 直接失败 |
| panic | 直接失败，不重试 |
| `ctx` 被取消 | 必须尽快返回。用 `context.Cause(ctx)` 区分 `CausePaused` / `CauseCancelled` / `CauseTimeout` / `CauseShutdown` |

暂停会打断当前这次尝试，恢复后用**同一个** `Attempt` 编号重新调用 `Run`，暂停不消耗重试次数。从哪里接着做由 harness 自己决定。

## 生命周期

```
Submit → Queued → Running → Succeeded | Failed | Cancelled
                  Running ⇄ Paused            (恢复时先回到 Queued)
                  Running → Settling → TimedOut
```

- **Queued**：等待空闲的并发槽位。优先级数值小的先跑，同优先级按提交顺序（FIFO）。
- **Timeout**：从第一次开始运行算起，覆盖所有尝试、退避和暂停的总时长。暂停后超过截止时间再恢复，会直接超时。
- **Settling**：截止时间到了，正在等当前这次尝试退出。

## 准入（`Admission`）

有些任务光有并发名额还不能开始，还要等别的资源，比如某个目录的写权限、某个接口的配额。编排层不知道这些资源是什么，只通过准入插点来问：

```go
type Admission interface {
    Admit(task Snapshot, ahead []Snapshot) error // 能开始就占住资源并返回 nil
    Release(taskID string)                       // 这次运行结束（完成、暂停、引擎关闭）时归还
}
```

- **能开始**：返回 nil，任务开始运行，占住的资源到 `Release` 为止。
- **要等**：返回 `*Blocked`，任务留在队列里，`Snapshot.Blocked` 写明原因，并发出一个 `blocked` 事件。派发**不会卡在它身上**，会接着评估后面的任务，所以它只会挡住争抢同一资源的任务。资源一释放，就会重新评估。
- **永远不能开始**：返回其它错误，任务直接失败。
- **公平**：`ahead` 是排在它前面、正在等待的任务。如果放它先走会抢走前面任务要的资源，公平的准入实现应该让它也等着，避免需要大范围资源的任务一直被小任务插队。
- **等待的时间不计入超时**：超时从任务第一次真正开始运行时才计算。

### 死锁

排队意味着任务之间会互相等待：排队的任务在等占着资源的任务（由 `Blocked.By` 说明），正在运行的任务在 `Wait` 里等别的任务。一旦形成循环，就永远解不开。编排层会检测这种循环：

- 循环里有排队中的任务时，让**最新排队的那个**以 `ErrDeadlock` 失败，错误信息里写出整个循环（例如 `a -> a1 -> c -> c1 -> a`）。等它的任务随之收到失败结果，自行决定怎么办，其余任务继续运行。
- 循环全由 `Wait` 构成时（比如两个任务互相等），让**造成循环的那次 `Wait`** 立即返回 `ErrDeadlock`。

## 控制面（`Orchestrator`）

`Submit`、`Pause`、`Resume`、`Cancel`、`Get`、`List`、`Wait`。`*Engine` 实现了这个接口；harness 通过 `Run.Orchestrator` 也能拿到同一个接口，这就是**跨任务编排**：harness 可以派生子任务（`Parent` 字段会自动填成当前任务）、等待子任务、暂停或取消兄弟任务。

父任务在 `Wait` 里等子任务时，会把自己的并发名额**借给排队的任务**，等完再拿回来（拿回时优先于普通排队的任务）。所以并发上限限制的是"同时在干活的任务数"，层层委派时上限设成 1 也不会卡死。等待期间父任务如果被暂停、取消或超时，`Wait` 会立即返回对应的原因。

选项 `WithAdmission` 用来接入准入插点。`Engine` 另外还有 `Forget`（清理已经结束的任务）、`AddTrigger` 和 `RemoveTrigger`。

## 触发器

```go
type Trigger interface {
    Name() string
    Interval() time.Duration
    Poll(ctx context.Context, now time.Time, cursor string) (tasks []Task, next string, err error)
}
```

定时触发器和事件触发器用的是同一个接口，cursor 里存什么由触发器自己决定：定时触发器存上次触发的时间，事件触发器存水位线。引擎会先提交返回的任务，全部被接受之后才保存 `next`。给任务用**确定性 ID**（从事件或触发时间推出来），重复提交同一个 ID 会被跳过，这样即使在提交和保存 cursor 之间崩溃，每次触发也只会生效一次。

## 持久化开关

- **不调用 `WithStore`**：纯内存运行，进程退出后状态就没了。
- **调用 `WithStore(s)`**：每次状态变化都会写入 `Store`。`Start` 时会恢复：已结束的任务保留为历史；暂停的任务仍然是暂停；排队中或运行中被打断的任务重新排队，`Attempt` 编号不变。触发器的 cursor 也会持久化。

`Store` 只有接口（`SaveTask` / `ListTasks` / `DeleteTask` / `GetCursor` / `SetCursor`），实现由你自己提供。

## 事件

`WithEventSink` 会在一个独立的 goroutine 上按顺序收到所有事件：每次状态变化发 `state.<state>`，每次重试发 `retry`，其余是 harness 通过 `Run.Emit` 发的自定义事件。

## 目录

```
*.go                框架本体（公开 API）
internal/memstore   内存版 Store，仅测试使用，外部无法 import
engine_test.go      用假 harness 验证所有编排语义
```

## 测试

```sh
go test ./...
```

只用假 harness，没有外部依赖。真实 harness 的端到端测试在 [runner](../) 包里。
