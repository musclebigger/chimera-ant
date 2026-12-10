# prompt

system prompt 的管理层：把 prompt 拆成可复用的片段，从一个 Markdown 文件目录加载，按指定顺序拼接成完整的 system prompt。只依赖 Go 标准库，不知道谁会使用这些 prompt。

## 片段

片段文件放在一个目录里，按用途分子目录（后端服务把它们放在数据目录的 `prompts/` 下）：

```
prompts/
├── roles/reviewer.md
├── rules/safety.md
└── formats/json.md
```

- 每个 `.md` 文件是一个片段，名字是去掉扩展名的相对路径，比如 `roles/reviewer`。
- 首尾空白会被去掉；空文件会报错；其它扩展名的文件会被忽略。

## 用法

```go
lib, err := prompt.Load(os.DirFS("data/prompts"))          // 从目录加载，改文件不用重新编译
lib, err := prompt.NewLibrary(map[string]string{...})      // 或者直接从内存里的片段构造
text, err := lib.Compose("roles/reviewer", "rules/safety") // 按顺序拼接，片段之间空一行
text, ok := lib.Fragment("roles/reviewer")                // 单个片段的内容
lib.Names()                                                // 所有片段名，已排序
```

想把 prompt 编译进程序，可以给 `Load` 传一个 `embed.FS`。片段名的规则由 `ValidName` 判断：相对路径、用 `/` 分隔、不带 `.md` 扩展名。

`Compose` 遇到不存在的片段名会返回 `prompt.ErrNotFound`。片段库加载后不可变，可以并发使用。

## 怎么交给 agent

prompt 层只负责拼出文本。哪个 harness 实例用哪些片段，在 factory 里绑定；拼出来的文本会**追加**到 agent 内置的 system prompt 后面，见 [factory](../../factory/)。
