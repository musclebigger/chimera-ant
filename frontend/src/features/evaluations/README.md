# Evaluation 观察页（#50 PR B）

从 Task Board 的已转交任务点击「查看过程」，进入 `/evaluations/:id`。页面归人类监控域，与 KCP 并列；只读观察，不承担任务转交、运行管理、判分、纠正或探针写入。

- 概况 GET `/api/evaluations/{id}` 的状态由 Task Board 提供。记录状态、SSE 连接状态、轮次和任务事实各自展示；收到回答记录的结尾后，概况仍每 3 秒读取，直到看板到达判分/未判分/失败终态。
- 实时事件由 `watch.ts` 管理。初次从头读，续接用最后连续接收的序号 `?after=`，不清空已经确认的事件；重复丢弃，缺口关闭旧连接后有限退避重试，显式其他 Evaluation 的事件拒收。损坏、不可读、缺失和网络问题不冒充完整；换 Evaluation 或离开时关闭连接、取消概况请求并防止迟到回调。
- `groups.ts` 按来源的空间、协作、轮次和 Agent 实例组织；旧记录没有身份时保留未知。Task Agents 的阶段、派发、汇报、退回、验收等事实独立呈现，按来源给出的协作 ID 定位；不从 ID 字符串猜测。
- 只显示后端实际记录的内容，不把判分答案或 verifier 交给答题 Agent。人发回纠正、探针、Runtime 权限隔离是 #50 后续范围，不在这个 PR。

## 验证

前端在 `frontend` 下运行 `npm run build`、`npm run lint`、`npm test`（脚本化事件/连接，无模型）。后端在 `backend/host` 运行 `go vet ./...` 和 `go test -skip E2E ./...`。

Edge 浏览器回归由 Go test 启动独立 host、Vite preview 及 Playwright Core，真实操作上传表单和观察页；需事先构建 frontend，安装 Edge（不自动下载浏览器）。

```sh
# 从 backend/host，脚本化 Answerer + 人为阻塞 verifier 的真实浏览器验收
FUWALLS_BROWSER=1 go test -run '^TestE2EObservationBrowserDelayedScoring$' -v -timeout 4m .

# 真模型：Task Board 实际上传 DABstep 第 5 题、运行三空间、Harbor 判分
FUWALLS_BROWSER=1 FUWALLS_HARBOR=harbor go test -run '^TestE2ETaskBoardEvaluatesBrowser$' -v -timeout 155m .
```

Windows PowerShell 先设置 `$env:FUWALLS_BROWSER='1'`，第二项另设置 `$env:FUWALLS_HARBOR` 为已准备的 Harbor 可执行程序。真模型验收使用 `backend/.env` 已配置的模型服务和 Docker，输出留在 `backend/host/.runs/<测试>/<时间>/`。浏览器测试上传真实任务、打开观察页、中途断开实际 SSE 响应及浏览器网络再续接，核对每个事件的序号、身份和代表性内容；刷新后的回放必须和后端一致。没有自然触发的分支在测试证据中标明，不虚报真模型覆盖。测试产物不进版本库。

最终前端的真实历史回放复查（仅复制已完成运行的看板记录和事件日志，不复制凭证、任务包或 verifier，不调用模型）：设置 FUWALLS_REPLAY_RUN 为之前通过的 TestE2ETaskBoardEvaluatesBrowser 运行目录，再执行 go test -run '^TestE2EObservationBrowserHistoricalReplay$' -v -timeout 3m . 。
