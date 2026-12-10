# prompt

system prompt 的管理层：把 prompt 拆成可复用的片段，从一个 Markdown 文件目录加载，按指定顺序拼接成完整的 system prompt。只依赖 Go 标准库，不知道谁会使用这些 prompt。

## 片段

片段文件放在 `backend/components/prompt/fragments/` 下，按用途分子目录：

```
fragments/
├── roles/reviewer.md
├── rules/safety.md
└── formats/json.md
```

- 每个 `.md` 文件是一个片段，名字是去掉扩展名的相对路径，比如 `roles/reviewer`。
- 首尾空白会被去掉；空文件会报错；其它扩展名的文件会被忽略。

## 用法

```go
lib, err := prompt.Load(os.DirFS("backend/components/prompt/fragments")) // 运行时读磁盘，改文件不用重新编译
text, err := lib.Compose("roles/reviewer", "rules/safety")              // 按顺序拼接，片段之间空一行
lib.Names()                                                             // 所有片段名，已排序
```

想把 prompt 编译进程序，可以给 `Load` 传一个 `embed.FS`。

`Compose` 遇到不存在的片段名会返回 `prompt.ErrNotFound`。片段库加载后不可变，可以并发使用。

## 怎么交给 agent

prompt 层只负责拼出文本。哪个 harness 实例用哪些片段，在 factory 里绑定；拼出来的文本会**追加**到 agent 内置的 system prompt 后面，见 [factory](../../factory/)。
