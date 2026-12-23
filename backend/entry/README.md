# entry

外部测试任务域（蓝图里的 entry 区域）。外部测试任务从这里进入系统。

现在只有 [taskpack](taskpack/)：外部测试任务包（蓝图对象 52）。Task Board（对象 58，接收和登记任务）以后也放在这个模块里。

## 外部测试任务包

一个任务包是一次外部测试任务，连同它的执行环境。组装出的 Agent 不内置这些，都由任务包带来：

- 任务类型（必填）
- 数据源目录与字段字典
- 查询接口
- 计算配额
- 访问权限
- 任务参数
- 题目与标准答案

Task Agents 把题目拆成任务派给 Worker，Worker 用任务包的查询接口在数据所在处计算，只把结果带回来。

每个包是 [packages](packages/) 下的一个目录，用清单 `package.json` 描述。只有清单进版本库；数据和由数据建成的查询库都不进版本库，由清单里每个文件的下载地址和 SHA-256 取回、校验：

```sh
cd backend/entry
go run ./cmd/fetch          # 下载所有包
go run ./cmd/fetch dabstep  # 只下载一个
```

已经存在且校验一致的文件不会重复下载；下载的文件和清单对不上时拒绝保留。

### 清单

| 字段 | 内容 |
|---|---|
| `name`、`title`、`summary` | 包名（a-z、0-9、`_`、`-`，字母开头）、标题、简介 |
| `task_type` | 任务类型，**必填**。它决定 Task Agents 用哪套提示词和 Skills |
| `data_sources` | 数据源目录：每个数据源是一张表。字段有名字（a-z、0-9、`_`，字母开头）、文件（CSV 带表头，或 JSON 对象数组）、类型、行数、字段字典（一份文档）和说明 |
| `documents` | 题目里的术语以之为准的文档，比如业务手册 |
| `tasks` | 题目文件：题数、是否带标准答案、难度分布、怎么判分 |
| `compute` | 计算配额：`query_timeout_seconds` 是每条查询的时限，`max_rows` 是每条查询最多带回的行数，`max_queries` 是一个任务最多查询几次；三项都必须大于 0 |
| `parameters` | 任务参数，比如重要性水平（可选） |
| `source`、`license`、`attribution` | 来源、许可与署名 |
| `files` | 组成这个包的每个文件：路径、下载地址、大小、SHA-256 |

`taskpack.Load` 读清单时，以下情况会拒绝并说明原因：

- 没有任务类型；
- 数据源、字段字典、文档或题目文件不在 `files` 里（这样就无法校验）；
- 文件路径跑出包目录；
- 两份文档或字典去掉扩展名后同名（读文档时按这个名字称呼）；
- 一个文件既是文档又是某个数据源的字段字典（文档人人可读，字典只随数据源的授权可读）；
- 配额没有设置；
- 有不认识的字段。

题目文件一行一个 JSON 对象，字段是 `task_id`、`question`、`guidelines`、`level` 和 `answer`。`taskpack.Questions` 读出题目，带答案的题目文件里每题都必须有答案，题数必须和清单一致。怎么判分不归任务包管，判分是 Evaluation 的事；清单只说明这些题打算怎么判分。

### 执行环境

`taskpack.Open(ctx, dir, task)` 为一个任务打开任务包：

- **完整**：打开前按清单校验每个文件，任何一个对不上都不打开。
- **建库**：每个数据源载入 SQLite 的一张表。
  - 库文件按它由哪些数据建成来命名（包目录下的 `taskpack-<指纹>.sqlite`），先在自己的临时文件里建，建完整了才改成这个名字。所以多个任务同时打开同一个包时，每个任务要么拿到完整的库，要么自己建一个；数据变了就另建新库，还在读旧库的任务照常读下去。旧库能删的会删掉。
  - CSV 按列推断类型：全是整数的为 INTEGER，全是数的为 REAL，全是 true/false 的存成 1/0，其余为 TEXT；空值为 NULL；没有列名的列叫 `unnamed_<序号>`。数字只认普通十进制写法，比如 `-7`、`0.5`、`2.5E-3`。带前导零的编码（比如 `0742`）、Go 认得的其他数字写法（比如 `0x1p3`、`2024_01`）、`nan`/`Inf` 这类词都按文本存。
  - JSON 对象数组每个对象一行，列按键第一次出现的顺序排列；嵌套的数组和对象存成 JSON 文本，用 `json_each`、`json_extract` 读取。一个键都没有的 JSON 数据源（比如 `[]`）建不出表，拒绝并说明原因。
- **授权**：`Task.Sources` 列出这个任务能读的数据源，不能为空，也只能是包里有的数据源。由 SQLite 的 authorizer 在引擎层逐条语句把关：只放行 SELECT、递归 WITH、函数调用（`load_extension` 除外），以及读取已授权的表和 JSON 表函数；读别的表、读库结构、PRAGMA、ATTACH、写入一律拒绝（`ErrNotGranted`）。连接还设置了 `query_only`，并以只读方式打开。
  - 被拒时只告诉任务它被授权了哪些数据源，不说被拒的是哪张表、哪一列；表或列不存在时也给同样的回答，这样任务无法据此猜出未授权表的名字。
  - 任务看到的数据源和字段字典只有授权给它的那些；包里的文档每个任务都能读。
- **一条语句**：一次查询只能是一条语句。SQLite 会把多条语句逐条执行，却只返回最后一条的结果，所以多条一律拒绝。字符串、带引号的名字和注释里的分号不算分隔。
- **配额**：每条查询只带回 `max_rows` 行，同时告知总行数；超过时限就中断。一个任务最多查询 `max_queries` 次，用完后再查返回 `ErrQuotaUsed`。
  - 给了 `Task.Usage` 时，次数记在这个文件里，任务打开的每个环境一起累计，比如工具服务被重新启动后接着计数。同一个任务同一时刻只在一个环境里做。
  - 没给时只在这一个环境里计数。

### 查询接口

`taskpack.Serve` 以 MCP 提供三个工具，作为工具交给 Agent 的 harness（`harness.Request.Tools`）：

| 工具 | 作用 |
|---|---|
| `list_sources` | 任务包与任务类型、本任务能用的数据源（每个是一张表，含字段和类型）、计算配额、任务参数、可读的文档 |
| `query` | 执行一条只读 SQL（SQLite 语法），返回制表符分隔的结果和总行数 |
| `read_document` | 读一份文档：包里的文档，以及已授权数据源的字段字典，按文件名（不带扩展名）称呼 |

host 自己就是这个工具服务：Agent 的 harness 用 `host taskpack-tools -package <包目录> -grant <数据源,…> [-usage <文件>]` 在 stdio 上启动它。

## 现有的包

| 包 | 任务类型 | 数据 | 题目 | 许可 |
|---|---|---|---|---|
| `dabstep` | 支付数据分析 | 13.8 万条支付交易（21 个字段，约 23.6 MB）、1,000 条费率规则、30 家商户资料、769 个商户类别码、8 个收单国家，加一份定义业务概念的手册 | 10 道开发题带标准答案，本地可判分；450 道正式题答案不公开，要提交官方排行榜判分 | CC BY 4.0 |

`dabstep` 来自 [DABstep](https://huggingface.co/datasets/adyen/DABstep)（Adyen 与 Hugging Face）：DABstep: Data Agent Benchmark for Multi-step Reasoning © 2025 by Alexander David Egg, Martin Iglesias Goyanes, Andreu Mora, Friso H. Kingma, Thomas Wolf, Leandro Von Werra，以 CC BY 4.0 授权。交易数据是合成的。

## 测试

```sh
cd backend/entry
go test -skip E2E ./...                  # 单元测试，不调用模型
go test -run E2E -v -timeout 40m ./...   # 功能测试，调用真模型
```

- **单元测试**：
  - 清单哪些情况会被拒绝、打开时的完整性校验；
  - 建库时的类型推断，只建一次、数据变了才重建；
  - 授权，包括用子查询、CTE、带库名、读库结构、PRAGMA、ATTACH、写入、`load_extension` 来绕过；被拒时不透露未授权的表和列，也分不出表是否存在；
  - 一次只能一条语句，字符串、带引号的名字和注释里的分号不算；
  - CSV 只把普通十进制当数字；没有列的 JSON 数据源被拒绝；文档不能重名；
  - 多个任务同时打开同一个包，以及数据变了之后新旧库各读各的；
  - 配额：行数、时限、次数，以及用使用记录文件在多个环境之间累计；
  - 题目读取；
  - 经 MCP 调用三个工具；
  - DABstep 已下载时，在真数据上答出第一道开发题。
- **功能测试**：真模型驱动的 Agent（Claude Code，模型配置在 `backend/.env` 的 `CC_BASE_URL`、`CC_MODEL`、`CC_API_KEY`、`CC_DIRECT`）只用任务包的工具，回答 DABstep 的简单开发题，并和标准答案比对。没有配置模型、没有 `claude` CLI 或没有下载 DABstep 时跳过。测试二进制本身就是 Agent 启动的工具服务。
