# evaluation

Evaluation 域（蓝图里的 evaluation 区域）。Task Board 把题交给 Evaluation（关系 50）；Evaluation 先由 Task Agents 回答，再用任务自带的 verifier 判分。判分归 Evaluation，Task Board 只负责展示（见 [entry](../entry/) 的 Task Board）。

## Evaluation

`evaluation.Evaluation` 实现 Task Board 声明的 `taskboard.Evaluation`：

1. 告诉看板「进行中」，交给 `Answerer`（Task Agents）回答。`Answerer` 拿到 Handover：Evaluation 的 ID、任务目录、任务包、授权的数据源，以及上一道题留下的记忆。它交回回答和要留给下一道题的记忆；
2. 告诉看板「已回答」；
3. 没有 verifier 的盲测题到此为止，不判分；有 verifier 的交给 `Verifier` 判分，得出 reward；没给 `Verifier` 就是出错。

回答失败和判分失败分开说明（`answering: …`、`scoring: …`）。

```go
e := evaluation.Evaluation{
    Answerer: answerer, // Task Agents
    Verifier: verifier.Harbor{Command: "/path/to/harbor", Jobs: "/data/harbor-jobs"},
}
go board.Run(ctx, e)
```

**还没有的**：正式的 `Answerer`。Knowledge Runtime 已经满足 Knowledge Runner（`Outcome`，#53），Semantic Agents 的变更请求也有了正式入口（#53）；缺的是 host 用发布的组装和正式的提示词组装三个空间（#53 的 PR 3）。现在三个空间的组装和提示词还在临时测试底座里，所以 host 还不组装 Evaluation，真的 Evaluation 由临时测试底座组装，跑功能测试。

## verifier

[verifier](verifier/) 按 Harbor 的方式判分：在任务的环境里（Docker），把回答放到任务的 artifact 上，跑任务的 `tests/`，读出 reward。

- **调用的是 harbor 命令**（Harbor 的 Python 库）。机器上要有 Docker，harbor 命令要能导入 Harbor 的 agent；
- **交付回答的 agent**：[fuwalls_deliver.py](verifier/fuwalls_deliver.py) 是一个 Harbor agent，只把给它的回答原样放到 artifact 上，什么别的都不做，所以判的就是交来的回答。它编译进 Go 程序（`go:embed`），每次判分写进临时目录，经 `PYTHONPATH` 交给 harbor；
- **每次判分一个 Harbor job**，留在 `Jobs` 目录下，里面有 verifier 的输出，供人查判分的经过；
- **没有 reward 就是出错，不算 0 分**：trial 出了异常、verifier 没有结果、结果里没有 `reward` 都算出错，连同 harbor 最后说的话一起返回；
- **context 结束就结束 harbor 命令，并清掉它留下的容器**：harbor 被直接结束时来不及停自己的容器（任务容器跑的是 `sleep infinity`），所以 Verify 随后按这次 job 的 trial 名，从容器和网络里找出 Harbor 的 Docker Compose 项目（Harbor 用 trial 名开头给项目起名；还没有容器、只建了网络的项目也找得到），`docker compose -p <项目> down`，容器、网络、卷一并删掉；别的项目不动。

## 测试

```sh
cd backend/evaluation
go test ./...                                                     # 单元测试，不需要 Docker
FUWALLS_HARBOR=/path/to/harbor go test -run TestHarborScoresDABstep -v -timeout 40m ./verifier   # 用真的 harbor 和 Docker
```

- **单元测试**：
  - Evaluation 用脚本化的 Task Agents 和 verifier：有 verifier 的判分，盲测题不判分，看板依次收到「进行中」「已回答」，回答失败、判分失败、没有 verifier 各自说明；
  - verifier 用测试程序自己扮演 harbor 命令：它会检查 job 的写法（只有一个任务和交付回答的 agent、绝对路径、agent 能从 `PYTHONPATH` 导入、artifact 路径、回答原样）。覆盖了回答原样判分（多一个换行也不算对），每次判分留一个 job，trial 异常、没有结果、没有 `reward`、harbor 命令失败都算出错，context 结束就结束 harbor 命令，并只拆掉这次 trial 的 Compose 项目，每个一次，从容器和网络里都找；docker 任一份列表失败时，另一份找到的照样拆掉，并报出哪份没列出来（测试程序也扮演 docker 命令）。
- **真的 harbor**：DABstep 第 5 题（数据先用 `go run ./cmd/fetch` 下载），回答 `NL` 得 1 分，回答 `BE` 得 0 分。PR #51 评审后另外手工验证过：任务容器起来之后取消，trial 的容器和网络都被删掉。
- **真模型的功能测试**在临时测试底座里（`TestE2ETaskBoard`）：把两道 DABstep 题作为一个 dataset 交给 Task Board；Task Agents 在真模型上经临时的 Worker 运行组和语义空间作答，第二题继承第一题的记忆；harbor 在 Docker 里判分；最后在看板上看每道题的状态和分数。
