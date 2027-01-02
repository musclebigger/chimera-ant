# Evaluation 观察页（#50 PR B）

从 Task Board 的已转交任务点击「查看过程」，进入 `/evaluations/:id`。页面归人类监控域，与 KCP 并列；只读观察，不承担任务转交、运行管理、判分、纠正或探针写入。

- 「查看语义产出」进入这次 Evaluation 的只读语义面板 `/evaluations/:id/kcp`（#64，在 [features/kcp](../kcp/)），那边的「查看过程」回到这里；面板还在加载、还没有语义版本、读不出来或拒绝这个 ID 时也能回来。
- 概况 GET `/api/evaluations/{id}` 的状态由 Task Board 提供。记录状态、SSE 连接状态、轮次和任务事实各自展示；概况每 3 秒读取，直到看板到达判分/未判分/失败终态，且记录流已经结束或停止；读取失败时保留最后一次的值，继续读取，恢复后清除错误。
- 实时事件由 `watch.ts` 管理。初次从头读，续接用最后连续接收的序号 `?after=`，不清空已经确认的事件；重复丢弃，显式其他 Evaluation 的事件拒收。损坏、不可读、缺失和网络问题不冒充完整；换 Evaluation 或离开时关闭连接、取消概况请求并防止迟到回调。
  - 网络中断：不限次数重连，间隔从 0.5 秒退避到最多 8 秒；概况从失败中恢复时立即重连，即使流看似仍然打开：代理后面的 host 断开时，浏览器收不到错误。概况没有失败过，但连续两次说还有事件或记录已写完，而流什么都没送来，也重连。断线期间的事件、记录结尾和看板终态在恢复后补齐。
  - 记录损坏（序号缺口、条数不符、格式错误）：最多重试 5 次，之后显示错误。两种计数都只在收到新事件时清零，连接成功不清零。
  - 停止：事件属于其他 Evaluation、记录不可读或没有留下、服务以 400/404 拒绝。EventSource 不给出 HTTP 状态，异常关闭时另发一次请求读状态；5xx 可能只是代理或服务暂时不可用，继续重连。
- `groups.ts` 按来源的空间、协作、轮次和 Agent 实例组织；旧记录没有身份时保留未知。Task Agents 的阶段、派发、汇报、退回、验收等事实独立呈现，按来源给出的协作 ID 定位；不从 ID 字符串猜测。
- 只显示后端实际记录的内容，不把判分答案或 verifier 交给答题 Agent。人发回纠正、探针、Runtime 权限隔离是 #50 后续范围，不在这个 PR。

## 验证

前端在 `frontend` 下运行 `npm run build`、`npm run lint`、`npm test`（脚本化事件/连接，无模型）。后端在 `backend/host` 运行 `go vet ./...` 和 `go test -skip E2E ./...`。

Edge 浏览器回归由 Go test 启动独立 host、Vite preview 及 Playwright Core，真实操作上传表单和观察页；需事先构建 frontend，安装 Edge（不自动下载浏览器）。

```sh
# 从 backend/host，脚本化 Answerer + 人为阻塞 verifier 的真实浏览器验收
FUWALLS_BROWSER=1 go test -run '^TestE2EObservationBrowserDelayedScoring$' -v -timeout 4m .

# 脚本化 Answerer，浏览器断网超过 30 秒，期间回答结束并判分；恢复后不刷新页面，自动补齐
FUWALLS_BROWSER=1 go test -run '^TestE2EObservationBrowserOutage$' -v -timeout 4m .

# 脚本化 Answerer，代理后面的 host 断开连接、再停掉重启，页面收不到错误也要自动补齐
FUWALLS_BROWSER=1 go test -run '^TestE2EObservationBrowserHostRestart$' -v -timeout 4m .

# 脚本化 Answerer 和合成的语义层，观察页与语义面板往返：加载中、等待构建、读不出来、暂时断开、构建后、指定版本、未登记的 ID
FUWALLS_BROWSER=1 go test -run '^TestE2EObservationBrowserSemanticLayer$' -v -timeout 4m .

# 真模型：Task Board 实际上传 DABstep 第 5 题、运行三空间、Harbor 判分
FUWALLS_BROWSER=1 FUWALLS_HARBOR=harbor go test -run '^TestE2ETaskBoardEvaluatesBrowser$' -v -timeout 155m .
```

Windows PowerShell 先设置 `$env:FUWALLS_BROWSER='1'`，真模型一项另设置 `$env:FUWALLS_HARBOR` 为已准备的 Harbor 可执行程序。真模型验收使用 `backend/.env` 已配置的模型服务和 Docker，输出留在 `backend/host/.runs/<测试>/<时间>/`。浏览器测试上传真实任务、打开观察页、中途断开实际 SSE 响应及浏览器网络再续接，核对每个事件的序号、种类和身份，并按种类各抽查一条内容；刷新后再逐条核对序号、种类和身份。没有自然触发的分支在测试证据中标明，不虚报真模型覆盖。测试产物不进版本库。

最终前端的真实历史回放复查（仅复制已完成运行的看板记录和事件日志，不复制凭证、任务包或 verifier，不调用模型）：设置 FUWALLS_REPLAY_RUN 为之前通过的 TestE2ETaskBoardEvaluatesBrowser 运行目录，再执行：

```sh
go test -run '^TestE2EObservationBrowserHistoricalReplay$' -v -timeout 3m .
```
