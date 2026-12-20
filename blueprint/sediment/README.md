# sediment

临时测试底座（`backend/testbed`，不进版本库，真组件开发完后删除）沉淀下来的东西，删掉底座后仍然保留：

- `prompts/`：给临时 agent 写的提示词，跑下来有效的留作真组件提示词的底稿。每个 prompt 的状态（待验证、真模型跑通、跑后修改过）和它属于哪个组件，见 `/project` 页面，数据在 `src/implementation.js` 的 `sediment` 里。
- 开发经验直接记在 `src/implementation.js` 的 `sediment` 里，在 `/project` 页面对应组件下显示。

testbed 里的 prompt 改过并重新跑通后，再复制到这里覆盖。
