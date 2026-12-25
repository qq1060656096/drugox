---
id: ch08
title: 仓库的文档写上新命令
part: 3
depends_on: []
status: done
touches:
  - cmd/drugox/README.md
  - docs/architecture.md
  - docs/tutorial/02-module.md
  - docs/tutorial/02-module.en.md
  - templates/README.md
verify:
  - 'go test -count=1 ./docs/'
  - 'grep -q "module resource add" cmd/drugox/README.md'
  - 'grep -q "module resource add" docs/architecture.md'
  - 'grep -q "module resource add" docs/tutorial/02-module.md'
  - 'grep -q "module resource add" docs/tutorial/02-module.en.md'
---

## 目标

仓库的文档里，`drugox module resource add` 有一处写全（`cmd/drugox/README.md` 的一节），别处一句话加链接；因为它和第 3 章而过时的几句话改对。

## 背景

- 前两篇做好了命令 `drugox module resource add <模块> <资源>`：给已有的模块加一张表的增删改查。先看帮助 `go run ./cmd/drugox module resource add --help`，并在临时项目里实际跑一遍（`go run ./cmd/drugox new shop --replace <本仓库的路径>`，进去 `module new order`，再 `module resource add order order_item --dry-run` 和不带 `--dry-run` 各一次），文档以帮助和实际输出为准。要点：
  - 加的东西：`internal/module/<模块>/` 的 `biz`、`biz/biztest`、`data`、`service`、`entry` 里各一个 `<资源>.go`（`entry` 是 `<资源>_http.go`、`<资源>_cmd.go`）和测试；一个迁移，文件名里的模块段是目标模块；`translations/zh-CN.toml` 里缺的译文；`module.go` 的四处（service 变量、`Boot`、`Routes`、`Commands`）。
  - 只加不改；和已有代码重名的名字带资源名（`OrderItemHTTP`、`orderItemRecord`、`ErrOrderItemNotFound` 等），和业务无关的工具（`parseID`、`printJSON` 等）共用。
  - 新资源的命令是并列的 `order_item create|get|list`，路由 `/order_items`；应用没有 `serve` 时不生成 HTTP 接口。
  - `module.go` 不是通常的写法时代码照样生成，要加的几行打印出来。
  - 拒绝：分租户的模块（`tenant-db` 的模块、`saas` 的 `goods`）、没有自己的表的模块（如 `--consume` 生成的）、名字已经存在、项目没有数据库。
  - 参数只有 `--plural`、`--dry-run`；没有 `--with-queue`、`--with-job`。
- 第 3 章改了 `drugox module consumer add`：`Module` 函数里有几个 service 变量时，其中正好有一个是和模块同名的 `<模块>Service` 就用它并自动注册；以前有几个变量就只打印代码让人手工加。
- 文档的规矩（仓库 `AGENTS.md` 的“文档”一节）：每件事只在一个地方写全，别处一句话加链接；文档用中文；`docs/tutorial/` 有英文版 `<名字>.en.md`，两份一一对应、标题层级相同，改一份同步改另一份；`go test ./docs/` 检查相对链接、锚点和中英文对应。
- 要改的地方：
  - `cmd/drugox/README.md`：命令的参考在这里写全。相关的现有内容：“添加模块和迁移”一节；它后面那句“模块已经有了、后来要再处理一个 topic 的消息时，见……；要再发一种事件时没有命令，手工加，见……”；说版本要一致的那句（列了 `module new`、`module consumer add`、`cache add`、`queue add`）；“给已有的模块加消费处理”一节里“由哪个 service 处理”那一条；讲 `--dry-run` 的那一段（逐个列了各命令打印什么）。
  - `docs/architecture.md` 的“生成器”一节有一张表，每个命令一行（从哪里来、做什么）。
  - `docs/tutorial/02-module.md` 和 `.en.md` 的“进一步了解”里“让 AI 编程助手加功能”那一条：现在说 `module new` 只生成新模块，加接口、命令、任务、消息“或者再加一个资源”都交给 AI 编程助手。
  - `templates/README.md`：讲模块样板和功能标记的地方提到了 `module new` 和 `module consumer add` 各打开哪些功能。

## 步骤

- [x] 8.1 看帮助、在临时项目里跑一遍，记下输出。
- [x] 8.2 `cmd/drugox/README.md`：
  - 在“添加模块和迁移”后面、“给已有的模块加消费处理”前面加一节“给已有的模块加一个资源”，写法照“给已有的模块加消费处理”那一节：一两句说什么时候用（以及关系不大时用 `module new`）、命令和 `--dry-run` 的例子、参数的表、“加上什么”的表（文件 → 内容）、几条说明（只加不改、名字的规则、`module.go` 接不上时怎么办、哪些模块会被拒绝、加完后执行什么）。输出的例子贴实际跑出来的。
  - “添加模块和迁移”后面那句指路的话里加上“要再加一张表的增删改查时，见……”。
  - 说版本要一致的那句、讲 `--dry-run` 的那一段各加上这个命令。
  - “由哪个 service 处理”那一条按第 3 章的新规则改。
  - 文件里别处说“给已有的模块加资源要手工做 / 交给 AI”的话，改成指向新的一节。
- [x] 8.3 `docs/architecture.md`：生成器的表在 `module consumer add` 后面加一行 `drugox module resource add`：从同一份模块样板的增删改查部分来；换好名字、重名的带上资源名之后，放进已有模块的各层，加迁移和缺的译文，在 `module.go` 里接上，只插入，定不了位置时打印出来。
- [x] 8.4 `templates/README.md`：讲功能标记的那一句里补上 `module resource add` 打开哪些功能（`crud`，应用有 `serve` 时加 `http`）；提到“改样板时要注意什么”的地方补一句：样板里包级名字改了，`cmd/drugox/internal/cli` 的 `TestResourceNames` 会失败，要跟着改那里的改名表。
- [x] 8.5 `docs/tutorial/02-module.md` 和 `.en.md` 的那一条：再加一个资源用 `drugox module resource add <模块> <资源>`（教程里命令直接写 `drugox`，不写 `go tool drugox`），链接到 `cmd/drugox/README.md` 新加的那一节；加接口、命令、任务、消息仍然交给 AI 编程助手，这部分不变。英文版链接的文档没有英文版时，照文件里已有的写法标 `(in Chinese)`。
- [x] 8.6 全仓库搜一遍还有没有过时的说法：`grep -rn "再加一个资源\|another resource\|只生成新模块\|only generates new modules" --include="*.md" docs cmd README.md README.en.md`，逐条看要不要改（`templates/profiles/` 下的由第 7 章改，不动）。

## 不要做

- 不改 `templates/profiles/` 下的文件（第 7 章）和任何 Go 代码。
- 不在 `cmd/drugox/README.md` 以外的地方把命令再写全一遍。
- 不改 `docs/grow/`、`docs/saas/`：这两套教程不用这个命令。
- 不改 `docs/guides/upgrade.md`：新命令不影响已有项目的升级步骤。
- 文档和命令的实际行为对不上时，以行为为准；觉得行为有问题时在文件末尾写明，不要在文档里写成希望的样子。

## 怎么算做完

- 第一条：文档检查通过：相对链接和锚点有效，教程中英文两份标题层级对应、英文版链接到英文版。
- 后四条：四处文档都写到了这个命令。
- 另外通读一遍 `cmd/drugox/README.md` 新加的一节：只看这一节就知道怎么用、会加什么、什么时候会被拒绝。

## 做完后的说明

2026-12-25 做完。按要求没有执行 `verify` 里的命令（没有跑 `go test ./docs/`）；链接的锚点是对着标题和 `docs/docs_test.go` 的 `slug` 手工核对的。

**8.1 实际执行**

在 `mktemp -d` 的临时目录里 `go build -o <临时目录>/drugox ./cmd/drugox`，`drugox new shop --mod-path example.com/shop --replace <仓库>`，进去 `drugox module new order`，再 `drugox module resource add order order_item --dry-run` 和不带 `--dry-run` 各一次（`DRUGOX_LANG=zh-CN`）。输出和第 5 章记的一样，`cmd/drugox/README.md` 贴的是中文的那份。另外用 `--no-tidy` 的项目只试了检查和报错（没有编译）：

- 同一个资源加第二次、资源和模块同名、模块不存在：报错，退出码 1。
- `Boot` 改成 `Boot: boot(&svc),` 之后：文件照样新建，`module.go` 不动，打印要加的四处。
- `--commands migrate` 的项目：没有 `_http` 文件，“下一步”里没有 `curl`。
- `module new --consume` 生成的模块、`queue` 的 `bookimport`、`wecom-bot` 的 `bot`：报“没有自己的表”。
- `tenant-db` 的 `book`：报“数据分租户”。`hello`：报项目没有数据库。
- `lite`、`queue`、`standard`、`standard-queue` 的 `book`、`lending`、`notice`：`--dry-run` 通过（`lite` 的 `book` 多改一个 `translations/zh-CN.toml`、多建一个 `service/imports_test.go`）。
- `saas` 的五个模块（包括 `goods`）：都报“不是 drugox module new 生成的那种写法：……data 里没有新资源的代码要用的 now”，见下面。

临时目录用完已删。

**改了什么**

- `cmd/drugox/README.md`：加一节“给已有的模块加一个资源”（`### `，在“添加模块和迁移”的内容后面、“给已有的模块加消费处理”前面，锚点 `#给已有的模块加一个资源`）；“添加模块和迁移”里指路的那句、说项目要有数据库的那句、说版本要一致的那句各加上这个命令；“由哪个 service 处理”按第 3 章的规则改；“预演”一段加上这个命令。文件里原来没有“给已有的模块加资源要手工做 / 交给 AI”的话，没有别的要改。
- `docs/architecture.md`：生成器的表加一行。
- `templates/README.md`：开头一句和“模块样板”一节的第一句提到样板也给 `module resource add`、`module consumer add` 用；“生成规则”里功能标记那一条补上它打开的功能，另加一条讲改名的表和 `TestResourceNames`；“修改后检查”里 `go test ./cmd/drugox/...` 的注释补上 `TestResourceNames`。
- `docs/tutorial/02-module.md`、`.en.md`：“进一步了解”里原来的一条拆成两条，前一条讲 `module resource add` 并链接到上面那一节，后一条还是“让 AI 编程助手加功能”，去掉了“或者再加一个资源”。

**8.6 搜的结果**

任务里的那条 `grep` 现在只搜到教程第 2 章中英文刚改的两行。`touches` 之外没有过时的说法；下面几句没有错，只是没提新命令，没有动：

- `docs/guides/troubleshooting.md`：“全局装的 drugox 和项目依赖的版本不同”一条只举了 `module new`；“项目是用 `drugox new --profile hello` 生成的”一条说“这两个命令拒绝执行”（`module new`、`migrate new`），`module resource add` 也拒绝。
- `docs/guides/upgrade.md`：“全局装的 `drugox` 版本不同时，`module new` 会报错”（任务说了不改这个文件）。
- `cmd/drugox/README.md` 讲 `hello` 的那段“`module new`、`migrate new` 也不能用”：没加，“添加模块和迁移”开头那句已经写了三个命令。

**行为上觉得有问题的地方（文档照行为写）**

- profile `saas` 的 `goods` 确实加不了，但报的不是“数据分租户”：`resourceModule.check` 先查 `data` 包有没有 `Data`、`NewData`、`now`，`goods` 的 `data` 包没有 `now`，所以报“模块 goods 不是 drugox module new 生成的那种写法……要加一张表，用 drugox module new goods_tag 生成一个模块”，没有指向 `docs/agent/module-resource.md`。命令的帮助把 `goods` 归在分租户的模块里并说“报错里会说该怎么做”，文档里也这样归类，另写了一句 `saas` 别的模块是因为写法不同加不了。要报分租户的那句得把查 `Tenancy` 挪到前面，是 Go 代码，这一章不能动。
- 接不进 `module.go` 时，中文输出里“在哪加”的四行说明还是英文（`in Module, after the service variables:` 等，第 5 章已经说明没有翻译）。文档里没有贴这一段输出。

**和上面写的不一样的地方、拿不准的地方**

- 步骤 8.3 没让加链接，表里别的行也没有，新加的一行没有链接到 `cmd/drugox/README.md`。
- 输出的例子贴的是中文（`zh-CN`）的输出，并注明了界面语言；文件里以前没有贴过命令的输出，没有先例。
- `docs/tutorial/02-module.en.md` 里新链接后面标了 `(in Chinese)`（任务要求的，第 3 章起的英文版都这样标），但这个文件里原有的指向中文 README 的链接都没有标，现在只有这一处标了。
- 教程里举的例子是 `drugox module resource add review review_reply`：`review` 是这一章用 `module new` 生成的模块，没有在教程的项目里实际跑这一条。
- 参数的表只有 `--plural`、`--dry-run` 两行；“加上什么”的表多写了 `biz/biztest`、测试和迁移各一行，`service/imports_test.go`、各层的 `doc.go` 写在“名字的规则”一条里。
