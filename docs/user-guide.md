# OrangeCount 使用指南

这份文档面向**账本使用者**：你想校验一个 Beancount 账本、查一个数字、看一张报表、记一笔账、或者把账本交给别的工具。全部按"我想做什么"组织，每条命令都在这台机器上实测过。

参阅 [构建与兼容性检查](../README.md#compatibility-checks)、[Fava 功能对照](fava-contract-map.md) 和 [规划指南](planning-user-guide.md)。

---

## 1. 它能做什么

| 能做 | 说明 |
| --- | --- |
| 校验账本 | 读入整个 include 图，报语法错和会计错，给中文修复建议 |
| 查询 | 用类 SQL（BeanQuery 子集）查分录、余额、价格 |
| 报表 | 资产负债表、损益表、试算平衡、持仓、商品、事件、统计 |
| 写入 | 网页工作台里新增/编辑条目、快速录入、导入，带备份和回滚 |
| 导出 | 导出纯 Beancount v3 源快照给 Fava 等工具；查询结果导出 XLSX/ODS |

**产品边界**：OrangeCount 是 Go 原生的单二进制程序，不执行 Python plugin。插件效果需要迁移为标准账本指令、Go 原生导入器或 OrangeCount 写入流程。它也不联网取价，不做税务申报，不替你决定账务处理。

核心设计：**你手写的 `.bean` 是唯一真相**。没有隐藏数据库，报表全部由源文件现算。

---

## 2. 安装

```sh
cd /Users/breestealth/Development/OrangeCount
make build
ln -sf "$PWD/bin/orangecount" ~/.local/bin/orangecount   # 可选，装成全局命令
```

只需要 Go，不需要 Python、Node 或容器。之后示例里的 `orangecount` 都可用 `bin/orangecount` 代替。

---

## 3. 五分钟上手

```sh
cd ~/Documents/FinanceBook
orangecount check --semantics v3 --locale zh-CN main.bean
```

没有输出、退出码 0，就是通过。

```sh
orangecount serve --semantics v3 --locale zh-CN --addr 127.0.0.1:5100 main.bean
```

浏览器打开 <http://127.0.0.1:5100>。**端口要换**：macOS 的 AirPlay 接收器占着默认的 5000。

---

## 4. 账本怎么组织

- **入口文件**：含 `include` 的那个 `.bean`。所有命令都传它，工具自己顺着 include 走。
- **备份**：网页写入会留 `<文件名>.orangecount.bak`；导出替换非本工具生成的文件时也会留同名备份，并写一份 `<文件名>.orangecount.published` 发布记录。把 `*.orangecount.*` 加进 `.gitignore`，别提交。
- **只读保证**：`check`、`query`、`serve` 都不写账本文件。只有你在网页里保存、提交快速录入、导入时才写。

---

## 5. 校验

```sh
orangecount check --semantics v3 main.bean                    # 英文
orangecount check --semantics v3 --locale zh-CN main.bean      # 中文
orangecount check --semantics v3 --json main.bean              # 机器可读
```

**看退出码，不要找"0 errors"提示**。通过时一个字都不打印。

| 退出码 | 含义 |
| --- | --- |
| 0 | 无 error 级诊断 |
| 1 | 至少一条 error |
| 2 | 参数用法错误 |

每条诊断长这样：`路径:行:列: error 代码`，例如

```
main.bean:42:3: error E-EVAL-POSTING: posting references an account outside its open lifecycle
  -> Align the posting with the account lifecycle (help: diagnostics/E-EVAL-POSTING)
```

### 看某个错误码怎么修

```sh
orangecount help diagnostics/E-EVAL-POSTING
orangecount help --locale zh-CN diagnostics/E-EVAL-ACCOUNT
```

每个码都有：属于哪个阶段、什么含义、该查什么、安全步骤、改前改后示例。**先读指引再动手**，不要凭一行消息猜修法。

### 常见错误码

| 代码 | 含义 | 常见原因 |
| --- | --- | --- |
| `E-EVAL-ACCOUNT` | 根名不是已配置的账户类型，或账户名非法 | 写了 `Acme:X`；中文根名但没开 `account_root_scheme` |
| `E-EVAL-POSTING` | 记账日期在账户开户前或销户后 | 补记历史忘了补 `open` |
| `E-EVAL-UNBALANCED` | 交易不平衡 | 金额写错、漏一条腿 |
| `E-EVAL-INFER` | 省略的金额推不出来 | 两条腿都省略且币种不唯一 |
| `E-EVAL-BALANCE` | 余额断言失败 | 期初没对齐，或断言金额过时 |
| `E-EVAL-CURRENCY` | 账户不允许该币种 | `open` 时列了币种，记账用了别的 |
| `E-EVAL-INVENTORY` | 卖出的库存超过持有量 | 先买后卖顺序错，或成本批次不符 |
| `E-EVAL-PAD` / `E-EVAL-PAD-UNUSED` | pad 来源不可用 / pad 没被余额断言用到 | pad 和断言没配对 |
| `E-EVAL-OPTION` | 选项不支持、值非法、根名冲突 | 拼错 `name_*`，或两种类型同名 |
| `E-PARSE-DIRECTIVE` | 指令未知或格式错 | 关键字拼错，如 `opne` |
| `E-SOURCE-UTF8` | 文件不是合法 UTF-8 | 从 Windows 复制来的 GBK 文件 |

---

## 6. 会计语义：legacy 与 v3

`check`、`query`、`serve`、`export` 默认使用 `v3`。从旧版升级前，请先对比持仓成本、收益和余额。

| 配置 | 适用 |
| --- | --- |
| `legacy` | 早期未迁移账本 |
| `v3` | Beancount v3 语义，**推荐** |

同一个账本在两种配置下数字可能不同。差异来自 booking 标注、pad 语义、容差推断等。别猜，直接比：

```sh
orangecount compare-semantics main.bean                     # 汇总
orangecount compare-semantics --details main.bean            # 逐条明细
orangecount compare-semantics --fail-on-change main.bean     # 有差异退出 1，可放进脚本
```

需要沿用旧口径时，给对应命令显式加 `--semantics legacy`。上述对比只检查 OrangeCount 内部两种模式。迁移前还要用官方 Beancount 独立核对重要金额。Python 插件会触发 `E-PLUGIN-UNSUPPORTED`。这是 Go 原生产品边界，不是待安装的 Python 运行时。请将插件产生的分录或校验规则迁移到标准账本指令、Go 原生导入器或 OrangeCount 写入流程。

---

## 7. 查询

```sh
orangecount query --semantics v3 main.bean "SELECT account, sum(number) AS total FROM postings GROUP BY account ORDER BY total DESC"
```

### 两种引擎，列不一样

| `--format` | 引擎 | `accounts` 表有哪些列 |
| --- | --- | --- |
| `json` / `csv` | 兼容查询 | `account`, `currency`, `balance`, `opened` |
| `typed-json` / `typed-csv` | 类型化 BeanQuery 子集 | 只有 `account` |

类型化引擎的 `postings` 表有：`account`、`currency`、`number`、`balance`、`date`、`year`、`month`、`day`、`payee`、`narration`、`flag`、`tags`、`links`、`cost`、`weight`、`price`、`id`、`type`。

`--json` 和 `--csv` 是**兼容格式**的别名，不等于 typed。

### 实测可用的查询

```sql
-- 各账户余额排行
SELECT account, sum(number) AS total FROM postings GROUP BY account ORDER BY total DESC

-- 各支出账户合计（正则过滤；没有 LIKE）
SELECT account, sum(number) AS total FROM postings WHERE account ~ '^Expenses' GROUP BY account ORDER BY total DESC

-- 按月支出
SELECT year, month, sum(number) AS total FROM postings WHERE account ~ '^Expenses' GROUP BY year, month ORDER BY year, month

-- 每个账户每个币种的余额（要 --format csv，走兼容引擎）
SELECT account, currency, sum(balance) AS balance FROM accounts GROUP BY account, currency ORDER BY account

-- 某段时间的流水
SELECT date, narration, account, number, currency FROM postings WHERE date >= '2026-01-01' ORDER BY date

-- 计数
SELECT count(*) AS n FROM postings
```

### 三条硬规则

1. **不同币种不能相加**。库存类数值跨币种求和没有意义。要按 `currency` 过滤，或只查一个账户。
2. **没有 `LIKE`**。用 `~` 做正则匹配。
3. **金额是精确十进制**。不要当浮点处理，也不要自己重排小数位。

### 导出查询结果到表格

```sh
orangecount query --format csv --semantics v3 main.bean "..." > out.csv
```

XLSX/ODS 只能从工作台的 HTTP 接口拿（见下一节）。

---

## 8. 报表与工作台

### 启动

```sh
orangecount serve --semantics v3 --locale zh-CN --addr 127.0.0.1:5100 main.bean
```

| 参数 | 作用 |
| --- | --- |
| `--addr` | 只接受回环地址 |
| `--repair` | 初次校验失败时打开受限修复页面 |
| `--document-root` | 把票据目录指到账本目录之外 |
| `--locale` | `en` 或 `zh-CN` |
| `--sensitive-logs` | 只在本地排障时用，可能把账本内容打进日志 |

先确认端口空闲：`lsof -iTCP:5100 -sTCP:LISTEN -n -P`，没输出就是空的。

### 修复无法打开的账本

```sh
orangecount serve --repair --locale zh-CN main.bean
```

普通 `serve` 在初次校验失败时仍会退出。修复页面仅展示诊断和已加载文件，报表、导入及其他接口暂停。点击文件名后修改源码，选择“校验并保存”。整个账本通过校验后，工作台会在同目录备份原文件，保存成功后自动打开报表。第一次备份使用 `<文件名>.orangecount.bak`，已占用时依次尝试 `.bak.1`、`.bak.2`。备份不会自动清理，请留意磁盘空间。

每次只能修改一个文件，切换文件会丢弃草稿。混合换行文件需要增删行、多个文件必须同时修改、入口文件不可读、编码损坏或表单超过 8 MiB 时，请使用外部编辑器。若其他程序已修改文件，先保留自己的草稿，再重新加载。

### 页面

```text
/                        损益表（首页）
/income_statement        损益表    /balance_sheet   资产负债表
/trial_balance           试算平衡  /journal         日记账
/query                   查询      /holdings        持仓

/holdings/by_account  /holdings/by_currency  /holdings/by_cost_currency
/holdings/by_root_account  /holdings/by_commodity

/commodities  /documents  /events  /statistics
/editor       /import     /options /help
/source       /diagnostics /errors /quick-profile /planning
```

### HTTP 接口

工作台只监听回环地址，接口可直接用 curl 或脚本调。GET 接口只读；POST 写入接口会做同源校验（请求带 `Origin` 或 `Referer` 时，其主机必须与 `Host` 一致）。

```text
GET  /api/v1/status
GET  /api/v1/diagnostics
GET  /api/v1/diagnostics/context?path=<文件>&line=<行号>
GET  /api/v1/source
GET  /api/v1/options
GET  /api/v1/help?topic=diagnostics/<CODE>&locale=zh-CN
GET  /api/v1/reports/<name>?format=json|csv
GET  /api/v1/query?q=<查询>&format=json|csv|xlsx|ods

GET  /api/v1/import/targets
GET  /api/v1/import/adapters
POST /api/v1/import/preview
POST /api/v1/import/commit

GET  /api/v1/prices
POST /api/v1/prices/fetch
POST /api/v1/prices/preview
POST /api/v1/prices/commit
```

#### 报表接口

核心报表名与 `orangecount report` 一致：`accounts`、`balance-sheet`、`commodities`、`documents`、`events`、`holdings`、`income-statement`、`journal`、`prices`、`statistics`、`trial-balance`；也接受常见别名（如 `balance_sheet`、`balancesheet`），以及工作台额外的 `pivot` 和 `errors`。`format` 支持 `json`（默认）和 `csv`，其他值返回 400。

常用查询参数：`account`、`filter`（FQL）、`period`（`all|year|quarter|month`）、`time`（`all|YYYY|YYYY-MM|YYYY-Qn`）；`journal` 追加 `from`、`to`、`flag`、`kind`、`payee`、`narration`、`tag`、`link`；`holdings` 追加 `as_of`、`valuation`（`at-cost|market-value`）、`currency`、`aggregation`；`trial-balance` 在 Web 接口返回层级视图。

```sh
curl -s 'http://127.0.0.1:5100/api/v1/reports/balance-sheet?format=json&account=Assets'
curl -sG 'http://127.0.0.1:5100/api/v1/reports/journal' \
  --data-urlencode from=2026-01-01 --data-urlencode to=2026-01-31 \
  --data-urlencode format=csv
```

查询接口支持直接下表格：

```sh
curl -sG 'http://127.0.0.1:5100/api/v1/query' \
  --data-urlencode "q=SELECT account, sum(number) AS total FROM postings WHERE account ~ '^Expenses' GROUP BY account" \
  --data-urlencode format=xlsx -o expenses.xlsx
```

#### 导入接口

`GET /api/v1/import/adapters` 返回 Go Importer registry 的适配器清单（内置 `beancount` 与 `csv`）；`GET /api/v1/import/targets` 返回可追加的目标文件和当前 `snapshot_id`。

`POST /api/v1/import/preview` 接收 JSON：`path`（单个文件名，扩展名要匹配适配器）、`content`、可选 `adapter`（省略时按注册表顺序自动识别）、`mapping`（如 `offset_account`、`currency`）和 `date_layout`（仅 `csv` 适配器可用）。返回 `preview_id`、`valid`、`diagnostics`、`rows` 和 `diff`。导入不能增加 `include` 或 `plugin` 指令。

`POST /api/v1/import/commit` 接收 `preview_id`、可选 `target`（默认入口文件）和 `expected_snapshot_id`；预览是单次使用且会过期，快照变化返回 409。提交通过 `authoring.Writer` 原子追加、保留备份并全量重新校验。

```sh
curl -s http://127.0.0.1:5100/api/v1/import/adapters
curl -s http://127.0.0.1:5100/api/v1/import/preview \
  -H 'Content-Type: application/json' \
  -d '{"path":"bank.csv","mapping":{"offset_account":"Equity:Imported","currency":"USD"},"content":"date,account,amount\n2026-01-03,Assets:Cash,5\n"}'
# 从预览响应复制 preview_id 后再提交
curl -s http://127.0.0.1:5100/api/v1/import/commit \
  -H 'Content-Type: application/json' \
  -d '{"preview_id":"<preview_id>","target":"main.bean"}'
```

#### 价格接口

价格源与 CLI 的 `price` 命令共享同一套 Go 实现：离线 `manual`、`fixed`、`csv`，以及显式在线源 `ecb`、实验性 `eastmoney`、实验性 `yahoo` 和 `sge`。`GET /api/v1/prices` 返回当前可用 source 列表和 `snapshot_id`（若有）。

`POST /api/v1/prices/fetch` 接收价格源参数：`source`、`base`、`quote`、`date`，按来源附带 `rate`（`fixed`）、`quotes` 数组（`manual`）、`csv` 文本（`csv`）、`symbol`（`yahoo`）或 `product`（`sge`）；返回 `{"quote":{...}}`。在线源在 Web API 中始终使用官方默认 endpoint，传入非空 `endpoint` 会以 400 拒绝（`endpoint` 覆盖只保留给 CLI 的测试或镜像场景）。上游返回 429 时 Web API 返回 429；其他上游 HTTP 失败（含 5xx）、连接失败或响应解析失败统一返回 502。

```sh
curl -s http://127.0.0.1:5100/api/v1/prices/fetch \
  -H 'Content-Type: application/json' \
  -d '{"source":"fixed","base":"EUR","quote":"USD","date":"2026-08-06","rate":"1.10"}'
```

`POST /api/v1/prices/preview` 额外接收 `target`（include 图中的显示路径，默认入口文件）和 `expected_snapshot_id`，返回 `valid`、`preview_id`/`token`、`snapshot_id`、`target`、`quote`、`entry`、`directive`，不写账本。`POST /api/v1/prices/commit` 接收 `preview_id`（或 `token`）与 `expected_snapshot_id`（或 `snapshot_id`），校验预览与当前快照一致后原子追加 `price` 指令、保留备份并全量重新校验，返回 `published`、`snapshot_id`、`backup`、`target`、`directive`、`quote`、`entry`。预览 token 是单次使用、30 分钟过期且绑定预览时的快照和确切报价；提交不会重新访问上游，因此上游报价在预览后变化也不会漂移。同一 token 的并发提交只有一个成功；重复、过期或未知 token 返回 404，快照变化返回 409。

```sh
curl -s http://127.0.0.1:5100/api/v1/prices/preview \
  -H 'Content-Type: application/json' \
  -d '{"source":"fixed","base":"EUR","quote":"USD","date":"2026-08-06","rate":"1.10","target":"main.bean"}'
# 从预览响应复制 preview_id 与 snapshot_id 后再提交
curl -s http://127.0.0.1:5100/api/v1/prices/commit \
  -H 'Content-Type: application/json' \
  -d '{"preview_id":"<preview_id>","expected_snapshot_id":"<snapshot_id>"}'
```

### 一个重要限制

报表来自**启动时加载的快照**加上之后每次写入。你在工作台外面直接改了 `.bean`，界面不会自动看到，需要让它重载。判断依据是 `/api/v1/status`。

---

## 9. 写入

**常规条目没有命令行写入命令。** 价格获取有独立的 `orangecount price preview/apply` 受控流程（见第 15 节）；其余两条路径安全模型相同。

### 路径 A：工作台里的受控流程

| 做什么 | 在哪 |
| --- | --- |
| 新增一条标准指令 | 右上 `+` → Add Entry |
| 快速记几笔两腿交易 | `+` → Quick 标签 |
| 带语法高亮改源文件 | `/editor` |
| 导入文件并核对差异 | `/import` |
| 上传或移动票据 | `/documents` |

快速录入有两套严格语法，不做自然语言理解：

```text
# 显式形态
28 CNY @微信 -> @餐饮 : 工作午餐 #报销

# 模板形态
午餐 28 @微信
```

生成的两条腿都带明确金额和币种，符号按资金流向，不写入任何私有元数据。别名解析不唯一时**报错，不猜**。先预览再提交，提交是一次原子追加，也是本次会话可撤销的最后一步。

### 路径 B：直接改源文件

适合表单表达不了的内容：`metadata`、`custom` 指令、批量调整。

```sh
orangecount check --semantics v3 main.bean    # 1. 先确认基线是干净的
cp main.bean main.bean.manual.bak             # 2. 自己的后悔药
# 3. 改文件，保持周围格式
orangecount check --semantics v3 main.bean    # 4. 改完必须还是干净的
```

规则：

- 保持原文件风格：同样的日期写法、两空格缩进、同样的元数据顺序。
- 新交易放到日期相近的邻居旁边。求值按日期排序，位置不影响会计，但影响人看。
- 一次只改一处，不要顺手格式化无关行。
- 别把备份提交进仓库。

### 写入安全模型

每次写入都做：全量重新求值 → 失败就从备份回滚并返回诊断 → 成功才发布新快照。

### 不要做的事

- 为了消除账户错误去改 `option`。通常错的是账户。
- 因为余额断言失败就删交易。要修断言或修分录，并先确认哪个才是错的。
- 在编辑器里有未保存内容时从外部改文件。
- 没先 `check` 就写入。否则你分不清是自己改坏了还是本来就坏。

---

## 10. 账户根名与多语言

账本的五个一级类型默认是 `Assets` / `Liabilities` / `Equity` / `Income` / `Expenses`。报表、图表、账户类型查询全部按这五个分类。

### 用中文（或其他语言）根名

在账本里加一行：

```beancount
option "account_root_scheme" "zh-Hans"
```

| 值 | Assets | Liabilities | Equity | Income | Expenses |
| --- | --- | --- | --- | --- | --- |
| `global`（默认） | Assets | Liabilities | Equity | Income | Expenses |
| `zh-Hans` | 资产 | 负债 | 权益 | 收入 | 支出 |
| `zh-Hant` | 資產 | 負債 | 權益 | 收入 | 支出 |
| `ja` | 資産 | 負債 | 純資産 | 収益 | 費用 |
| `ko` | 자산 | 부채 | 자본 | 수익 | 비용 |

之后可以这样写：

```beancount
2020-01-01 open 资产:钱包:微信 CNY
2020-01-01 open 收入:工资 CNY
```

要点：

- **英文五种在任何方案下都照常可用**，所以老账本不用改名就能启用。
- `global` 下写中文根名会报 `E-EVAL-ACCOUNT`，并提示需要这个 option。
- 同一个账本里两种写法可以混用，报表两边都会出现。
- 选项值接受常见写法：`cn`、`tw`、`jp`、`kr`、`简体中文`、`繁體中文`、`日本語`、`한국어` 等。写错的值得报 `E-EVAL-OPTION`，不会静默回退。

### 自定义根名

如果不想用内置词汇表，用 `name_*` 逐个改名：

```beancount
option "name_assets"      "Actifs"
option "name_liabilities" "Dettes"
option "name_equity"      "Capitaux"
option "name_income"      "Revenus"
option "name_expenses"    "Depenses"
```

改了以后旧的英文根名就不再生效。两个类型改成同名会报 `E-EVAL-OPTION`。

### 一个限制

启用本地化方案后**不能导出为纯 v3**——上游既拒绝这个 option 键，也只认 ASCII 根名。要从导出，账本必须用 `global`。

---

## 11. 导出

### 导出纯 v3 源快照

给 Fava、`beancount` 命令行等外部工具用：

```sh
mkdir -p /path/outside/the/ledger
orangecount export --semantics v3 -out /path/outside/the/ledger/book.bean main.bean
```

- 输出目录必须在账本入口目录**之外**。单文件可替换已有普通文件；有 include 的账本要输出到一个尚不存在的目录。
- 替换单文件时，如果目标处不是上一次导出的产物，旧文件保留为 `<文件名>.orangecount.bak`，不会被删除。这样目标处无论是普通文件还是 Finder 替身，原内容都还在。
- 重复导出到同一路径不会覆盖该备份：工具按 `<文件名>.orangecount.published` 判断目标是否仍是自己上次的输出。备份槽已被占用、又需要保留新的非导出内容时，导出会停止并提示你移走备份，而不是覆盖任何一方。
- 拒绝无法在 Go 原生 v3 工作流中表达的账本：AVERAGE booking、Python plugin、未登记 option、list/map 元数据、本地化根名方案。Python plugin 属于明确的产品边界。
- 发布前会把输出重新加载一遍并比对会计结果，所以拒绝时目标文件保持原样。
- `option "account_root_scheme" "global"` 这一行会从快照里删掉，因为上游不认这个键。

导出后可用官方 `bean-check` 校验目标文件。

### 把方言简写还原成标准 v3

```sh
orangecount dialectize -out /path/outside/the/ledger/book.bean main.bean
```

同样要求 `-out`，同样的保护。

---

## 12. 故障排查

| 现象 | 原因与处理 |
| --- | --- |
| `check` 无输出但退出码 1 | 有 error 级诊断但被 locale 或输出吞了？用 `--json` 看全量 |
| 报表数字和命令行不一致 | 检查是否有一端指定了 `--semantics legacy`，再核对日期和账户筛选 |
| 中文账户报 `E-EVAL-ACCOUNT` | 没加 `option "account_root_scheme"`，或值为 `global` |
| 查询过滤 `^Assets` 查不到东西 | 账本用了本地化根名，得过滤 `资产`/`資產`/`資産`/`자산` |
| `accounts.currency` 报 unknown column | 用了 typed 格式；改用 `--format csv` |
| `LIKE` 报语法错 | typed 引擎不支持，改 `~` |
| 端口起不来 | 5000 被 AirPlay 占用，换 5100 以上 |
| `serve` 拒绝启动，说 non-loopback | `--addr` 只能写回环地址 |
| 导出一句话失败 | 输出目录在账本目录内，或账本用了本地化根名/插件 |
| 网页写入后账本多出 `.bak` | 正常行为，加进 `.gitignore` |

---

## 13. Go-only 内置插件

OrangeCount 的插件是编译进二进制的 Go 实现：不在运行时加载外部插件，不启动外部解释器，也不联网发现插件。每个插件描述符声明 `name`、`version`、`kind`（`validator`、`report`、`pricesource`、`authoring`、`importer`）和 `capabilities`（`read-only` 或 `source-write`）。`authoring` 同时要求 `read-only` 与 `source-write`，其余类型只读。内置描述符在 `internal/plugins/builtin` 中显式登记；默认账本构建仍使用空 plugin set，因此登记内置能力不会改变现有账本结果。

### 查看内置插件

```sh
orangecount plugin list
orangecount plugin describe builtin.report.accounts
```

- `plugin list` 输出按名称排序的 JSON 清单：`{"plugins":[...]}`。
- `plugin describe <name>` 输出单个描述符 JSON；未知名称退出码 1，参数用法错误退出码 2。

| kind | 内置名称 |
| --- | --- |
| `validator` | `builtin.validator.core`（只读校验基线，显式注册的可选能力） |
| `report` | `builtin.report.<id>`：accounts、balance-sheet、commodities、documents、events、holdings、income-statement、journal、prices、statistics、trial-balance |
| `pricesource` | `builtin.pricesource.csv`、`builtin.pricesource.eastmoney`、`builtin.pricesource.ecb`、`builtin.pricesource.fixed`、`builtin.pricesource.manual`、`builtin.pricesource.sge`、`builtin.pricesource.yahoo` |
| `authoring` | `builtin.authoring.balance`、`builtin.authoring.note`、`builtin.authoring.price`、`builtin.authoring.transaction` |
| `importer` | `builtin.importer.beancount`、`builtin.importer.csv` |

需要显式启用内置插件集合时，在 `check`、`query`、`report`、`serve` 或 `export` 上使用 `--plugins builtin`。`--plugins none` 或不传该选项仍使用空 plugin set，默认保持 baseline 行为：

```sh
orangecount check --plugins builtin main.bean
orangecount serve --plugins builtin main.bean
```

---

### Importer registry

导入器注册表位于 Go 包 `internal/importer`，是编译进二进制的适配器目录，不读取运行时插件文件：

- `NewRegistry(...)` 按顺序注册适配器；空的 `Registry` 值也可直接使用。nil 实现、无效描述符或重复 ID 会被拒绝，且不改变已有注册。
- `NewCoreRegistry()` 注册内置的 `beancount` 和 `csv` 适配器。
- 查询使用归一化 ID（小写、去首尾空白）：`Lookup` / `Resolve` 取单个适配器，`IDs` / `Descriptors` 返回按 ID 排序的结果，`Detect` 按排序后的 ID 依次询问并返回首个识别输入者，`Convert` 解析适配器并校验返回值只含 `Source` 或 `Entries` 之一、不能同时携带。
- 适配器只把输入转换成标准 Beancount 源码或结构化 `authoring.Entry`，从不写账本文件；发布仍由预览、快照校验和原子写入完成。

内置适配器：

| ID | 标签 | 扩展名 | 说明 |
| --- | --- | --- | --- |
| `beancount` | Beancount source | `.bean`、`.beancount` | 原样透传标准 Beancount 源码；文件名无扩展名时按指令形状识别 |
| `csv` | Generic CSV | `.csv` | 表头必须含 `date`、`account`、`amount`，可选 `payee`、`currency`、`narration`；`mapping.offset_account` 默认 `Equity:Imported`，`mapping.currency` 默认 `USD`；可选 `date_layout`（strftime 格式，留空为 `%Y-%m-%d`）；输出文件名改为 `.bean` |

Web 的 `GET /api/v1/import/adapters` 直接返回该注册表的描述符投影；`POST /api/v1/import/preview` 省略 `adapter` 时按注册表顺序自动识别。

## 14. 报表 CLI

`orangecount report` 读取一个账本并输出核心报表的原生 Report IR：

```sh
orangecount report --semantics v3 main.bean balance-sheet
orangecount report --format text --account Assets:Bank main.bean balance-sheet
orangecount report --format csv --from 2026-01-01 --to 2026-01-31 main.bean journal
```

- 报表名：`accounts`、`balance-sheet`、`commodities`、`documents`、`events`、`holdings`、`income-statement`、`journal`、`prices`、`statistics`、`trial-balance`。
- 输出格式：`--format json|csv|text`，默认 `json`；`--json`、`--csv`、`--text` 是别名，三者不能同时使用。
- 通用过滤：`--account`、`--filter`（FQL）、`--period`（`all|year|quarter|month`）、`--time`（`all|YYYY|YYYY-MM|YYYY-Qn`）。
- `journal` 追加 `--from`、`--to`；`holdings` 追加 `--as-of` / `--as_of`、`--valuation`（`at-cost|market-value`）、`--currency`、`--aggregation`（`all|by_account|by_currency|by_root_account|by_cost_currency|by_commodity`）；`--param key=value` 可重复，用于其他 Provider 参数（如 `--param view=tree` 的试算平衡层级视图）。
- JSON 输出 `{id, title, tables:[{id, title, fields, rows}]}`，字段有序，单元格保留精确值；CSV/text 逐表输出，多张表之间空一行。
- 账本校验失败或参数不合法时退出码非 0，诊断信息写到 stderr。

## 15. 价格 CLI（离线与实验性在线源）

`manual`、`fixed`、`csv` 只读本地数据，不发起网络请求。`ecb`、`eastmoney`、`yahoo` 和 `sge` 是显式选择的在线源：不传 `--source` 且没有路由配置时不会访问网络，默认账本行为不变；其他未列出的来源（如 `http`）会被拒绝。

```sh
orangecount price fetch --source fixed --base EUR --quote USD --date 2026-08-06 --rate 1.10
orangecount price fetch --source manual --base USD --quote EUR --date 2026-01-20 \
  --quote-row 2026-01-01,USD,EUR,0.90 --quote-row 2026-01-15,USD,EUR,0.91
orangecount price fetch --source csv --base USD --quote EUR --date 2026-02-15 --csv prices.csv
orangecount price fetch --source eastmoney --base FUND_019305 --quote CNY --date 2026-12-18
orangecount price fetch --source yahoo --symbol AAPL --base AAPL --quote USD --date 2026-08-06
orangecount price fetch --source sge --product AU9999 --base AU9999 --quote CNY --date 2026-12-18
```

- `fixed` 只回答配置的那一对币种，返回请求日期上的固定汇率；`manual` 和 `csv` 选择请求日期当天或之前最近的一条报价。
- `manual` 用可重复的 `--quote-row DATE,BASE,QUOTE,RATE` 提供报价；CSV 文件表头必须精确为 `date,base,quote,rate`；汇率和金额都是严格的正十进制字符串，日期为 `YYYY-MM-DD`。
- `price fetch` 输出 `{"quote":{...}}`，不需要账本文件。

### 商品到价格源的路由配置（`orangecount.prices.json`）

可以用一个简单、可审计的 JSON 文件把商品 pattern 映射到在线源，省去每次手写 `--source`。路由只在显式提供配置时生效；没有配置就完全不联网。

- 显式传入 `--config FILE`，或在 `price preview` / `price apply` 中把 `orangecount.prices.json` 放在账本入口文件同目录（自动发现）。`price fetch` 没有账本参数，只能显式 `--config`。
- 同时传 `--source` 和 `--config` 会报错，避免两种来源混淆。

```json
{
  "version": 1,
  "routes": [
    { "pattern": "FUND_*", "source": "eastmoney" },
    { "pattern": "AU9999", "source": "sge", "product": "SHAU" },
    { "pattern": "AAPL", "source": "yahoo", "symbol": "AAPL" },
    { "pattern": "*", "source": "ecb" }
  ]
}
```

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `version` | 否 | 接受 `1`（默认，兼容旧配置）或 `2` |
| `default_quote` | v2 必填 | 默认报价币种（如 `CNY`）；v1 禁止此字段 |
| `target` | 否（仅 v2） | 默认写入的价格文件相对路径（如 `price.bean`） |
| `max_age_days` | 否（仅 v2） | `price status` 过期天数阈值，默认 `3`（允许 `0`） |
| `concurrency` | 否（仅 v2） | 批量取价并发上限（`1..16`，默认 `4`） |
| `routes[].pattern` | 是 | 商品名 glob，支持 `*` 和 `?`，大小写不敏感 |
| `routes[].source` | 是 | 只允许 `eastmoney`、`ecb`、`sge`、`tencent`、`yahoo` |
| `routes[].quote` | 否（仅 v2） | 单条路由的报价币种覆盖（如 `AAPL` 用 `USD`） |
| `routes[].name` | 否 | 源实例名，省略用默认名 |
| `routes[].symbol` | 否 | Yahoo symbol；省略回退到 `--base` |
| `routes[].product` | 否 | SGE 合约；省略回退到 `--base` |

- **匹配优先级**：按 `routes` 数组顺序逐条匹配，首个命中的规则生效，所以文件顺序就是优先级；把更具体的 pattern 写在前面。
- **未知 source**：加载配置时立即以 `invalid price route` 拒绝（未知字段同样拒绝），不会静默回退到别的源。
- **无匹配**：商品没有任何 pattern 命中时报 `no price route matches commodity` 并退出 1，不发起网络请求。
- **禁止隐式联网**：不传 `--source` 又没有配置文件时报 `source is required` 并退出 1；路由未命中同样不联网。离线源（`manual`、`fixed`、`csv`）不能写进路由，避免把网络调用隐藏在配置里。
- **参数覆盖**：路由模式下 `--base`（用于选择 pattern）、`--quote`、`--date` 仍必填；`--name`、`--symbol`、`--product` 可覆盖路由里的对应值；endpoint 只能通过显式 CLI 参数提供，不能写入路由配置；`--rate`、`--csv`、`--quote-row` 与路由配置互斥。
- 通过路由选中的在线源在 `price apply` 时同样需要 `--expected-directive` 绑定预览报价。
- `tencent`（实验性）：通过腾讯公开日线接口 `web.ifzq.gtimg.cn/appstock/app/fqkline/get` 读取 A 股/ETF（`sh`/`sz`/`bj`）与港股（`hk`）不复权收盘价；未传 `--symbol` 时自动识别 `STOCKA_XXXXXX`、`STOCKHK_XXXXX` / `HK_XXXXX` 或带市场前缀的代码；非交易日自动在 15 个日历日内回退至最近交易日。

### 批量检查与更新（`price status` / `price update`）

- `orangecount price status [--config FILE] [--date YYYY-MM-DD] [--quote CURRENCY] [--max-age-days N] [--json] entry.bean`：纯本地扫描截至指定日期的 Assets/Liabilities 非零持仓商品（排除报价币种自身），结合账本已有 `price` 指令和可选路由配置输出 `OK` / `STALE` / `MISSING` / `UNROUTED`。**永不联网，不修改账本。**
- `orangecount price backfill --from YYYY-MM-DD --to YYYY-MM-DD [--step daily|weekly|monthly] [--commodity CODE] [--dry-run | --apply] [--config FILE] [--target FILE] [--concurrency N] [--snapshot-id ID] [--expected-directive TEXT] [--json] entry.bean`：按时间区间批量补齐历史价格（`daily` 仅工作日，`weekly`/`monthly` 含结束日，单次上限 366 个日期点），自动跳过账本同日同价及回退去重；必须存在显式路由配置，默认 `--dry-run`，`--apply` 绑定快照与指令并绕过缓存重验。
- Web 工作台原生路由：`/prices`（价格状态总览 + Fetch/Preview/Commit，依赖 `GET /api/v1/prices/status` 与 `POST /api/v1/prices/*`）与 `/portfolio`（原生投资组合市值与成本页，依赖 `GET /api/v1/reports/portfolio`），不改动 Fava 标准侧边栏与视觉基线。
- `orangecount price update [--dry-run | --apply] [--config FILE] [--date YYYY-MM-DD] [--quote CURRENCY] [--target FILE] [--concurrency N] [--cache-dir DIR] [--snapshot-id ID] [--expected-directive TEXT] [--json] entry.bean`：必须存在显式路由配置（`--config` 或账本同目录 `orangecount.prices.json`），否则直接报错且不联网。默认执行 `--dry-run` 并发获取并跳过未路由和账本同日同价条目；只有显式 `--apply` 且同时提供 `--snapshot-id` 与 `--expected-directive` 时，才会绕过缓存重新校验并通过 `authoring` 原子追加、生成备份和全量重验。

### 在线源 `ecb`（ECB 每日参考汇率）

`ecb` 通过欧洲央行数据接口 `https://data-api.ecb.europa.eu/service/data/EXR` 读取 `D.<币种>.EUR.SP00.A` 每日参考汇率，即 1 欧元兑该币种的数量。请求格式为 `csvdata`，取 `OBS_VALUE` 与 `TIME_PERIOD` 列。

- 交叉汇率：ECB 只发布对欧元的汇率，非 EUR 币种对通过 EUR 用精确有理数换算，输出截断到 12 位小数；`--base` 与 `--quote` 相同或均为 `EUR` 时返回 1。
- 周末与节假日：请求日期不是 ECB 发布日时，会在有限历史窗口内查询（默认向前 10 个日历日），使用不晚于请求日的最近观察日；返回的 `quote.date` 始终是真实观察日而非请求日。若两条腿观察到不同日期，会对齐到窗口内二者共有的最近日期。
- 重试：429、5xx 和网络错误按有界指数退避重试（默认最多 3 次、初始 100ms），并尊重 `Retry-After`（秒数或 HTTP 日期，封顶 30 秒）；4xx 不重试；重试等待期间会响应 `context` 取消。
- 缓存：成功观察结果在当前 Go source 实例内缓存，带 TTL（默认 6 小时）与容量上限（默认 256 条，满时先清理过期再按插入顺序淘汰），并发安全；CLI 的 fetch/preview 还会使用持久价格缓存（见下文），因此跨进程的重复调用也可能不再联网。`--endpoint` 可覆盖默认地址用于测试或本地镜像。

### 实验性在线源 `eastmoney`（中国基金历史净值）

`eastmoney` 通过东方财富/天天基金 F10 历史净值 JSON 接口 `https://api.fund.eastmoney.com/f10/lsjz` 读取中国公募基金的单位净值（`DWJZ`）。该接口是页面使用的非正式公开接口，没有稳定契约或 SLA，可能变更字段、限流或直接拒绝请求，因此标记为 **experimental**，只接受显式 `--source eastmoney`，不会成为默认来源。

- 请求约定：`--base` 必须是 `FUND_` 加 6 位基金代码的 Beancount 商品名（如 `FUND_110022`、`FUND_019305`），`--quote` 必须是 `CNY`。返回的 `quote.date` 是不晚于请求日期的最近净值日期（`FSRQ`），`quote.rate` 是该日单位净值 `DWJZ`。
- 上游字段：请求 `fundCode`（6 位代码）、`pageIndex=1`、`pageSize=20`、`startDate=`、`endDate=<请求日期>`，并发送 `Referer: https://fundf10.eastmoney.com/`（缺少该请求头时上游返回 `ErrCode=-999`）。响应要求 `ErrCode=0`，净值取 `Data.LSJZList[].FSRQ` 与 `Data.LSJZList[].DWJZ`。
- 限制：只支持单位净值型基金；货币基金/收益展示型基金（`Data.FundType=005` 或 `Data.SYType` 非空）会以无可用报价拒绝。MVP 不处理累计净值、分红拆分调整、费率、份额确认日或非 CNY 计价，也不会自动写入账本；写入仍走 `price preview/apply` 的复核流程。
- 行为：429/5xx 和网络错误按有界指数退避重试（默认最多 3 次、初始 100ms），4xx 不重试；成功报价在当前 Go source 实例内缓存，并可通过持久价格缓存跨进程复用（见下文）。`--endpoint` 可覆盖 `ecb`、`eastmoney`、`yahoo` 或 `sge` 的地址，用于测试或本地镜像，不会改变默认地址或自动启用在线源。

### 实验性在线源 `yahoo`（海外股票和 ETF）

`yahoo` 使用 Yahoo Finance chart JSON endpoint 读取指定 symbol 在请求日期的日线 `close`。`--symbol` 是 Yahoo 代码，`--base` 和 `--quote` 是写入账本的商品和报价币种标签，不从响应元数据自动推断。它是显式 experimental source，默认不会联网。接口没有在本项目中承诺 SLA，可能限流或变更。

- 默认 endpoint 是 `https://query1.finance.yahoo.com/v8/finance/chart`。可用 `--endpoint` 指向测试服务或镜像。
- MVP 使用 `interval=1d`，按 UTC 日期匹配时间戳，只取 `close`。
- 不自动使用 adjusted close，也不自动做汇率换算。
- 行为：网络/读取错误、429 和 5xx 按有界指数退避重试（默认最多 3 次、初始 100ms、单次等待上限 2s），可通过 `YahooOptions.MaxAttempts`、`RetryDelay`、`MaxRetryDelay` 调整；429/5xx 响应带 `Retry-After`（秒数或 HTTP 日期）时按其等待并限制在上限内，其他 4xx 不重试，重试耗尽后返回错误。
- 成功收盘价仅在当前 Go source 实例内按 symbol+日期缓存，默认 TTL 5 分钟、容量 128 条（LRU 淘汰），可通过 `YahooOptions.CacheTTL`、`CacheCapacity` 控制；CLI 的 fetch/preview 还会使用持久价格缓存（见下文）。响应体沿用默认 1 MiB 上限和严格正十进制校验；请求与重试等待均响应 context 取消。
- 缺少日期、缺少 close 或非严格正十进制仍会失败。

### 在线源 `sge`（上海黄金交易所）

`sge` 从上海黄金交易所官方历史行情或上海金基准价页面读取 CNY/克报价。`--product` 可指定 `AU9999` 或 `SHAU`，默认使用 `--base`。页面结构变化会导致解析失败，写入仍然必须经过 preview/apply。

### 持久价格缓存

`price fetch`、`price preview` 以及 Web 的 `/api/v1/prices/fetch`、`/api/v1/prices/preview` 对在线源（`ecb`、`eastmoney`、`yahoo`、`sge`）使用一个持久化 JSON 缓存，减少对上游的重复请求。缓存完全位于账本之外，只读写缓存目录，绝不会修改账本源文件。

- 位置：默认 `<用户缓存目录>/orangecount/prices/quotes.json`（Linux 通常为 `~/.cache/orangecount/prices`，macOS 为 `~/Library/Caches/orangecount/prices`）。CLI 用 `--cache-dir <目录>` 覆盖，传空串关闭缓存；`serve` 用 `--price-cache-dir <目录>`（同样传空串关闭）。操作系统无法报告用户缓存目录时缓存自动禁用。
- 键隔离：缓存键由来源标识（类型、名称、symbol/product、endpoint 覆盖）和请求（base、quote、date）共同决定，不同来源或不同请求不会互相命中。
- TTL 与容量：条目默认 6 小时后过期，缓存默认最多 1024 条；写满时先清理过期条目，再按写入时间淘汰最旧条目。
- 原子与并发：写入采用临时文件加 `rename` 的原子替换，进程内并发安全；缺失、损坏或版本不匹配的缓存文件按空缓存处理并在下次写入时替换，不会阻塞报价获取。
- `price apply` 不读取缓存，仍会重新获取报价并校验快照与 `--expected-directive`，因此报价漂移会被拒绝。Web `commit` 完全不读取缓存也不重新取价，而是写入预览 token 中绑定的报价，所以预览之后上游报价变化不会漂移。
- 离线源（`manual`、`fixed`、`csv`）不写入缓存。
- 可观测性：CLI `price fetch`/`price preview` 和 Web `/api/v1/prices/fetch`、`/api/v1/prices/preview` 的 JSON 顶层额外输出 `cache` 字段（`status` 为 `hit`、`miss` 或 `bypass`，`hit` 布尔值，`source`/`kind` 来源标识，可选 `reason`，`stored`/`store_failed` 表示本次写入结果，命中时附带 `cached_at` 与 `expires_at`）；`quote` 对象本身和 `FetchCached` 签名保持不变，旧调用与现有 Quote JSON 完全兼容。缓存读取错误按 miss 处理并标记 `reason=cache_error`，写入失败只标记 `store_failed` 且不会让读取到的报价变成缓存命中；`QuoteCache.Stats()` 提供 `hits`、`misses`、`stores`、`store_failures` 与 `entries` 计数。apply/commit 的绑定语义不变，响应不新增 cache 字段。

### 预览与提交

`price preview` 和 `price apply` 接收入口账本路径，可选 `--target <文件>` 指定 include 图中的目标文件（默认入口文件）。preview 输出的 `directive` 就是报价绑定令牌：apply 时会重新读取同一价格源，并把该指令与 `--expected-directive` 逐字比对，防止 preview 与 apply 期间报价发生漂移。

- 在线源（`ecb`、`eastmoney`、`yahoo`、`sge`）的 apply **必须**传入 `--expected-directive`，缺少时退出 2，不会静默写入新报价。
- 离线源（`manual`、`fixed`、`csv`）报价确定，`--expected-directive` 可选；传入时会校验，不一致则退出 1。

绑定不落盘、不引入隐藏数据库：令牌只是 preview 已展示的 `price` 指令文本，apply 时随快照 ID 一起显式回传。`preview` 只读，不写账本、不产生备份：

```sh
orangecount price preview --source fixed --base EUR --quote USD --date 2026-08-06 \
  --rate 1.10 main.bean
# 输出 valid、snapshot_id、target、quote、entry、directive
```

`price apply` 必须带预览返回的 `--snapshot-id`，并重新读取同一价格源：

```sh
orangecount price apply --source fixed --base EUR --quote USD --date 2026-08-06 \
  --rate 1.10 --snapshot-id <snapshot_id> --expected-directive "2026-08-06 price EUR 1.10 USD" main.bean
```

提交时会再次获取报价并校验当前快照 ID；不一致就退出 1，不写账本。对在线源还会校验 `--expected-directive` 与本次获取的指令是否一致，报价漂移时退出 1。一致时通过 `authoring` 原子追加 `price` 指令、保留备份并全量重新求值，成功后输出 `published`、`snapshot_id`、`backup`、`target`、`directive`、`quote`、`entry`。缺少 `--snapshot-id` 退出 2，在线源缺少 `--expected-directive` 退出 2，来源、校验或写入失败退出 1。

## 16. 命令速查

```sh
# 校验
orangecount check --semantics v3 [--plugins builtin|none] [--locale zh-CN] [--json] main.bean

# 修复指引
orangecount help [--locale zh-CN] diagnostics/<CODE>

# 查询
orangecount query --semantics v3 [--format json|csv|typed-json|typed-csv] main.bean "<SQL>"

# 核心报表
orangecount report --semantics v3 [--format json|csv|text] [--account <账户>] [--filter <FQL>] main.bean <report-name>

# 价格：查看报价、预览和提交
orangecount price fetch --source manual|fixed|csv|ecb|eastmoney|yahoo|sge --base <币种或商品> --quote <币种> --date <YYYY-MM-DD> [--cache-dir <目录>] [来源参数]
orangecount price preview --source manual|fixed|csv|ecb|eastmoney|yahoo|sge ... [--cache-dir <目录>] [--target <文件>] main.bean
orangecount price apply --source manual|fixed|csv|ecb|eastmoney|yahoo|sge ... --snapshot-id <ID> [--expected-directive <D>] [--target <文件>] main.bean

# 语义对比
orangecount compare-semantics [--details] [--fail-on-change] main.bean

# 工作台
orangecount serve [--repair] [--semantics v3|legacy] [--locale zh-CN] [--addr 127.0.0.1:5100] \
  [--document-root DIR] [--price-cache-dir <目录>] [--sensitive-logs] main.bean

# 导出纯 v3 快照 / 还原方言
orangecount export --semantics v3 -out <目标> main.bean
orangecount dialectize -out <目标> main.bean

# 查看编译进二进制的内置插件清单
orangecount plugin list
orangecount plugin describe <plugin-name>

# 账单导入预览（支持 alipay / wechat / cmb-credit / cgb-credit / csv / beancount）
orangecount import list [--format text|json]
orangecount import preview [--adapter auto|alipay|wechat|cmb-credit|cgb-credit|csv|beancount] [--account <账户>] <账单文件.csv>

# 账本健康体检（缺失/过期价格、长期零余额账户、疑似重复交易与诊断汇总）
orangecount doctor [--format text|json] [--config <orangecount.prices.json>] main.bean

# 只读对账与查漏（支持同时传入支付宝/微信/招行/广发多份账单，自动跨渠道去重，不修改账本）
orangecount reconcile [--format text|json] [--window 2] [--account <账户子串>] [--only-missing] main.bean <账单1> [账单2...]
```
