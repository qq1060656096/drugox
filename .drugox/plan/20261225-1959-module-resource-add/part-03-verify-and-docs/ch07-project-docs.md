---
id: ch07
title: 生成项目里的说明改成用新命令
part: 3
depends_on: []
status: done
touches:
  - templates/profiles/*/docs/agent/**
  - templates/profiles/*/AGENTS.md.tmpl
  - templates/profiles/*/README.md.tmpl
  - templates/profiles/*/README.en.md.tmpl
  - cmd/drugox/internal/cli/agent_docs_test.go
verify:
  - '! grep -rqn "module-crud" templates cmd docs README.md README.en.md'
  - 'test "$(ls templates/profiles/*/docs/agent/module-resource.md.tmpl | wc -l | tr -d " ")" = 8'
  - 'go test -count=1 ./templates/...'
  - 'go test -count=1 -run "TestNewAgentDocs|TestNew" ./cmd/drugox/internal/cli/'
---

## 目标

用 drugox 生成的项目里，`AGENTS.md`、`docs/agent/`、中英文 README 讲“给已有的模块再加一个资源”时，写的是命令 `go tool drugox module resource add <模块> <资源>`，不再让人先生成参照模块再手工搬代码。说明文件从 `module-crud.md` 改名 `module-resource.md`。

## 背景

- 前两篇做好了命令 `drugox module resource add <模块> <资源>`（生成的项目里写 `go tool drugox module resource add ...`，用项目固定的版本）。先看一遍它的帮助：`go run ./cmd/drugox module resource add --help`，以帮助和实际行为为准。要点：
  - 在 `internal/module/<模块>/` 的 `biz`、`biz/biztest`、`data`、`service`、`entry` 里各加 `<资源>.go`（`entry` 是 `<资源>_http.go`、`<资源>_cmd.go`）和测试，加一个迁移（文件名里的模块段是目标模块），补 `translations/zh-CN.toml` 缺的译文，在 `module.go` 的 `Module` 函数、`Boot`、`Routes`、`Commands` 里接上。
  - 和模块已有代码重名的名字带资源名：`orderItemRecord`、`OrderItemHTTP`、`NewOrderItemHTTP`、`OrderItemCommand`、`ErrOrderItemNotFound`、`OrderItemStatusActive`、`orderItemHTTPError`、`biztest.NewOrderItemRepo` 等。只共用和业务无关的工具：`Data`、`NewData`、`now`、`parseID`、`queryInt`、`printJSON`。
  - 新资源的命令是并列的 `order_item create|get|list`，路由是 `/order_items`；应用没有 `serve` 时不生成 HTTP 接口。
  - `module.go` 不是通常的写法时，代码照样生成，要加的几行打印出来。
  - 拒绝的情况：分租户的模块（`data` 包有 `Tenancy`）、没有自己的表的模块（没有 `data` 包，如 `module new --consume` 生成的）、名字已经存在。
  - 没有 `--with-queue`、`--with-job`；有 `--plural`、`--dry-run`。
- 要改的文件。除了 `hello`，8 个 profile（`empty`、`lite`、`queue`、`standard`、`standard-queue`、`tenant-db`、`saas`、`wecom-bot`）各有一份：
  - `docs/agent/module-crud.md.tmpl`：现在 44 行，讲手工做法（生成参照 `module new order_item --no-register` → 按表把代码移进目标模块 → 迁移改名 → 清理）。8 份一字不差。
  - `docs/agent/module-reference.md.tmpl`：给已有模块加功能的公共步骤，第一段和表里提到“模块里再加一个资源”并链接 `module-crud.md`。
  - `AGENTS.md.tmpl` 的“给已有模块加功能”一节的表，最后一行是 `模块里再加一个资源（新表的增删改查） | docs/agent/module-crud.md`；“命名”一节讲文件怎么按资源分。
  - `README.md.tmpl` 和 `README.en.md.tmpl`：有一段说 `module new` 只生成新模块，加 HTTP 接口、命令行、后台任务、消息“或再加一个资源”时让 AI 编程助手按 `docs/agent/` 做。
- 约束：
  - `templates` 包的 `TestProfilesInSync` 要求各 profile 同一路径的文件一字不差，除非登记在 `templates/profiles_test.go` 的 `different` 里。`docs/agent/` 下的文件各 profile 必须一样；`AGENTS.md.tmpl`、README 是否登记为不同，改之前先查这份名单，一样的文件 8 份改成一样的，不同的各改各的。
  - `.tmpl` 文件里有模板条件（`{{if .Has "serve"}}` 等），改的时候保持模板能渲染；`TestNewAgentDocs`（`cmd/drugox/internal/cli/agent_docs_test.go`）用几种能力生成项目，检查 `AGENTS.md` 列出的说明文件都存在、说明里的链接有效、提到的 `go tool drugox <命令>` 和 `make` 目标真实存在。它第 34、60 行附近写死了 `module-crud.md`。
  - 文档用中文；`README.en.md.tmpl` 是英文，和中文版一一对应。说明是给 AI 编程助手和开发者看的，写具体的命令和文件名。

## 步骤

- [x] 7.1 跑一遍命令看实际结果：在临时目录用 `go run ./cmd/drugox new shop --replace <本仓库的路径>` 生成项目，在里面 `module new order`，再 `module resource add order order_item --dry-run` 和不带 `--dry-run` 各执行一次，记下输出和生成的文件，写说明时以它为准。
- [x] 7.2 `module-crud.md.tmpl` 改名 `module-resource.md.tmpl` 并重写，8 个 profile 用同一份内容。结构：
  1. 适用于什么；和主资源关系不大时用 `go tool drugox module new` 建新模块，先问用户。
  2. 用命令加：`go tool drugox module resource add order order_item`，先 `--dry-run` 看会生成什么；它加了哪些文件、`module.go` 的哪四处；名字的规则（上面“要点”里的那些）。
  3. 命令打印了要手工加进 `module.go` 的代码时怎么办。
  4. 按业务写的部分：字段、索引、约束（改迁移、`data` 的 record、`biz` 的业务对象和 Params、`service` 的 Input 和 Output；校验写在 `biz` 的 Params 的 `validate` 标签上，默认值在工厂和 usecase 里）；要哪些接口和子命令；资源之间的关联写在 `biz`（如新建订单行时检查订单存在：`NewOrderItemUsecase` 也收 `OrderRepo`，订单不存在时返回单独的错误并在入口转成 400，不要让它落到 500 或被当成订单行不存在）。这部分从现在的 `module-crud.md.tmpl` 里保留，按新的名字规则改写。
  5. 新资源要发消息、要后台任务时：命令不带这两项，照 `module-queue.md`、`module-job.md` 用参照模块加（项目没有这项能力时这句不出现，沿用原文件里的模板条件）。
  6. 命令拒绝时（分租户的模块、没有自己的表的模块）：给出手工做法的简短版本，可以沿用原文件的“生成参照 → 移过来 → 迁移改名 → 清理”，但名字按新规则写。
  7. 检查：`make init`、`make check`、用命令或接口新建并查询一条。
- [x] 7.3 `module-reference.md.tmpl`：第一段和表里把“加一个资源”改成先用命令，链接指向 `module-resource.md`；这份文件其余的公共步骤（给已有模块加 HTTP 接口、命令行、任务、消息时用参照模块）不变。8 份一起改。
- [x] 7.4 `AGENTS.md.tmpl`：表的最后一行改成用命令并指向 `docs/agent/module-resource.md`；“命名”一节补一句：模块里第二个起的资源，和已有代码重名的名字带资源名，如 `OrderItemHTTP`、`orderItemRecord`、`ErrOrderItemNotFound`。各 profile 都改。
- [x] 7.5 `README.md.tmpl`、`README.en.md.tmpl`：那一段改成“再加一个资源用 `go tool drugox module resource add <模块> <资源>`；加 HTTP 接口、命令行、后台任务、消息时让 AI 编程助手按 `docs/agent/` 做”。中英文对应，各 profile 都改。
- [x] 7.6 `agent_docs_test.go`：`module-crud.md` 改成 `module-resource.md`（注释和 `want` 两处）；这个测试里检查“说明里的 `module new` 参数存在”的正则只认 `module new` 的参数，说明里出现 `module resource add` 的 `--plural`、`--dry-run` 时看它会不会误判，会的话按同样的思路扩一下（到 `module resource add` 命令上查参数）。

## 不要做

- 不改 `cmd/drugox/internal/cli/` 里除 `agent_docs_test.go` 以外的文件，不改命令的行为和帮助：说明和实际行为对不上时，以行为为准写说明；觉得行为有问题时在文件末尾写明。
- 不改仓库自己的文档（`cmd/drugox/README.md`、`docs/`），第 8 章做。
- 不改 `hello` 的文件（它没有 `docs/agent/`，也不能用这个命令）。
- 不改别的说明（`module-http.md`、`module-cmd.md`、`module-job.md`、`module-queue.md`）的做法，除非里面有指向 `module-crud.md` 的链接。
- 不往 `templates/profiles_test.go` 的 `different` 里加条目来绕过一致性检查。

## 怎么算做完

- 第一条：仓库里没有 `module-crud` 这个名字了（`.drugox/plan` 里的旧计划不算，不在检查范围）。
- 第二条：8 个 profile 都有 `module-resource.md.tmpl`。
- 第三条：`templates` 包的测试通过，包括 `TestProfilesInSync`（各 profile 的这份文件一字不差）。
- 第四条：`TestNewAgentDocs` 和生成项目的测试通过：`AGENTS.md` 列出的说明都存在，说明里的链接、命令、`make` 目标都真实存在。

## 做完后的说明

2026-12-25 做完。按要求没有执行 `verify` 里的 `go test`；执行过的只有 `go build ./...`（通过）、`gofmt -l cmd/drugox/internal/cli/agent_docs_test.go`（无输出）、`md5` 对照，以及用这时的代码构建的 `drugox` 在临时目录里生成项目看渲染结果（默认、`--queue none`、`--queue database`、`--commands migrate,version`、`--queue database --commands job,version`，和 `lite`、`queue`、`standard`、`standard-queue`、`tenant-db`、`saas`、`wecom-bot` 七个 profile）：`AGENTS.md`、`docs/agent/*.md`、中英文 README 里没有残留的模板标记，`AGENTS.md` 里每份说明正好列一次。

**改了什么**

- `docs/agent/module-crud.md.tmpl` 用 `mv` 改名 `module-resource.md.tmpl` 并重写，8 个 profile 一字不差。小节：用命令加（加了什么、名字）→ `module.go` 要手工加时 → 按业务写的部分 → 新资源要发消息、要后台任务时（项目没有这两项能力时整节不出现）→ 命令报错时（一张“报错 → 怎么办”的表，加“手工加”七步）→ 检查。模板条件三个：`$serve`（没有 `serve` 时不提 HTTP 接口、路由，`module.go` 写三处）、`$queue`、`$job`。
- `docs/agent/module-reference.md.tmpl`：第一段去掉“加一个资源”，另起一段说它先用命令；表的最后一行改成“先用命令，见 module-resource.md”。8 份一字不差。
- `AGENTS.md.tmpl`：表的最后一行改成用命令并指向 `docs/agent/module-resource.md`；“命名”一节在“文件”后面加一条讲第二个起的资源。`empty`、`lite`、`queue`、`standard`、`standard-queue`、`wecom-bot` 六份一字不差；`tenant-db`、`saas` 本来就登记在 `different` 里，表的那一行多半句：`tenant-db` 写分租户的 `book`、`lending`、`notice` 命令加不了，`saas` 写自带的五个模块命令加不了。
- `README.md.tmpl`、`README.en.md.tmpl`：8 个 profile 的那一段换成同样的文字（文件本身各 profile 不同）。
- `agent_docs_test.go`：注释和 `want` 里的文件名两处。检查参数的正则 `--(with-[a-z-]+|no-register)` 认不出 `--plural`、`--dry-run`，不会误判，没有扩。说明里的 `go tool drugox module resource add` 被 `drugoxCmd` 取成 `module resource`，`root.Find` 找得到，路径也对得上。

**实际执行看到的（步骤 7.1）**

输出和第 5 章“做完后的说明”里记的一样（13 个新文件、改 `module.go` 四处）。另外看到：

- `--profile lite` 的 `book` 加 `book_tag`：多一个 `service/imports_test.go`，修改的文件是 `translations/zh-CN.toml` 和 `module.go`。说明的“加了什么”里写了这两点。
- `--profile tenant-db` 的 `book`：报“数据分租户……请手工加资源，见项目的 docs/agent/module-resource.md”。
- `--profile saas` 的五个模块（`account`、`goods`、`oauth`、`tenants`、`verification`）都报“不是 drugox module new 生成的那种写法：……data 里没有新资源的代码要用的 now；要加一张表，用 drugox module new <资源> 生成一个模块”，没有走到分租户那一条。
- `--profile wecom-bot` 的 `bot`：报没有自己的表。
- `queue add database --dry-run`：会修改的文件里有 `docs/agent/module-resource.md`（它有按队列取舍的一节），和改名前的 `module-crud.md` 一样。

**觉得行为有问题的地方（没有改，这一章不能动命令）**

- 命令的帮助说 profile `saas` 的 `goods` 因为分租户加不了，实际报的是 `data` 包没有 `now`，并且让人用 `module new` 另建模块：`check` 里先查 `Data`、`NewData`、`now`，后查 `Tenancy`。对 `goods` 这样的模块，报分租户、指向手工做法更对路。说明里按实际行为写：这种报错“问用户：另建一个模块，还是照手工加放进这个模块”。

**和上面写的不一样的地方**

- 步骤 7.2 的第 3 点（`module.go` 要手工加）排在“名字”后面、“按业务写的部分”前面，和任务里的顺序一样；第 6 点“命令拒绝时”做成一张表，除了分租户和没有自己的表，还列了命令实际会报的另外几种：文件、名字或迁移已经有了，共用工具的签名不同，迁移分在几个分组，没有 `translations/zh-CN.toml`（后三种的报错都让人看这份说明）。
- 资源之间的关联那一条里，单独的错误举例叫 `biz.ErrOrderItemOrderNotFound`（原来是 `biz.ErrOrderNotFound`）：照“新资源的错误带资源名”的规则起的名字。
- `AGENTS.md.tmpl` 的“给已有模块加功能”一节开头那句（“不要凭记忆写：先用 module new 生成一个临时的参照模块……”）没有动，只在表的最后一行写了“不用参照模块，用命令”。

**留着的地方**

- `module-http.md.tmpl`、`module-cmd.md` 里还写着给第二个资源加入口时“已有的 `httpError`、`cmdError` 直接复用”，和命令的规则（处理错误的函数各用各的）不一致。任务说不改这两份的做法，没有动。
- `touches` 之外没有写死 `module-crud` 的地方：`templates/profiles_test.go` 只有目录条目 `docs/agent/`，`cmd/drugox/internal/cli` 的代码里是 `resourceDoc = "docs/agent/module-resource.md"`。剩下的只在 `.drugox/plan/` 的旧计划里。
