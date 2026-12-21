# semanticagents

Semantic Agents 空间（蓝图对象 39）为 Knowledge Runner 运行的那一侧：实现 [knowledge/runner](../../knowledge/runner/) 声明的 `Space` 接口。

空间是一条总线。Knowledge Runner 在空间里的入口是一个**不调用模型**的实例：

- 一层开始时，入口把这一层的对象按组织任务（分类、归并、关联、抽象）发布到对应的话题，没有任务的发到 `Topics[""]`；订阅这些话题的 Semantic Agents 接手，它们的发现又是新的事件，按订阅接力。
- 一波里没有人再发布，总线唤醒入口。入口问 Knowledge Runner 下一步：有下一层就发布下一层，没有就收尾。入口不订阅任何话题，所以只会在总线安静时被唤醒，不会在中途结束协作。

```go
space := &semanticagents.Space{
    Assembly: a,                 // 总线风格的组装，话题的发布者里有 Entry
    Entry:    "runner-entry",    // 入口实例的名字：Space 自己登记它
    Topics:   map[string]string{"": "nodes.new", "classify": "tasks.classify"},
    Render:   render,            // 把发到一个话题的对象写成订阅者收到的事件
}
runner := &krunner.Runner{Knowledge: runtime, Space: space, Budget: budget}
```

- **任务契约**（#6）：设了 `Contracts` 时，没有契约的任务不派发；成员是同一种 Semantic Agent，按事件写明的任务契约做事，结果按契约检查后再交给 Knowledge Runtime（检查由接收变更请求的一侧调用 `Contracts.Check`）。
- **轮数**：每次运行把 Knowledge Runner 给的轮数设为协作的 `MaxRounds`；用完时返回包着 `knowledge/runner.ErrRoundsExhausted` 的错误。
- **用量**：已开始的轮次（入口的也算）和成员的 harness 上报的 token（`harness.EventUsage`）累计起来，每次安静时交给 Knowledge Runner，结束时一并返回。超过 token 预算时立即取消协作，返回包着 `knowledge/runner.ErrTokensExhausted` 的错误。
- **登记**：入口登记在 Space 自己的注册表里，和 `Assembly.Harnesses` 里的实例放在一起；传进来的注册表不变。
- **Knowledge Runner 出错**：入口这一轮以永久失败结束，协作随之失败，Knowledge Runner 把运行记为失败退出。

## 测试

```sh
cd backend/agents/semanticagents && go test ./...
```

单元测试用脚本化的成员：每层按任务发到对应话题、总线安静时才问下一步并报告用量、轮数用完时报告、token 超过预算时立即停下、Knowledge Runner 出错时协作失败。真模型的功能测试在临时测试底座里，和 Knowledge Runner 一起跑。
