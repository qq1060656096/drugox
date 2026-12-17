# 0.3.x：重写文档（骨架）

**目标**：用下面三条检验重写后的文档：

1. 新人从 `go install` 开始，30 分钟内跑通 `saas` 示例；读完教程，知道每个示例的代码为什么这样写。
2. 写模块的人 1 分钟内能查到某件事怎么做：每件事只在一个地方写全，从首页两次点击就能到。
3. 文档写的和代码的实际行为一致。示例的运行步骤已经有 e2e 跟着测，其他命令的自动检查留到下一轮。

文档总量要减少：中文不超过现在的约 7150 行，英文从约 7140 行降到只剩根 README 和教程。

**已经定下的方向**（2026-12-17 讨论）：

- Drupal 文档只学两样：一是精选的 User Guide，全书一个贯穿场景，每篇格式固定；二是按组件分的 API 文档。不建维基那样的多层目录。Drupal 维基里已经有一整组 `[Obsolete]` 页面，Drupal 7 还挂在顶层，这正是要避免的。
- 英文版只保留根 README 和教程。
- 教程跟着图书示例走，一章对应一个示例。
- 自动化另起一轮，包括在 CI 里跑教程的命令、从命令树生成命令行参考、把 Go 片段换成 Example。

## 1 结构

```text
README.md、README.en.md          改写：一段介绍、快速开始、文档入口，不超过 60 行
docs/
  README.md                      改写：首页，只放入口，不超过 40 行；删除 README.en.md
  tutorial/                      新建：教程，中英文各一份
    README.md                    前言和目录
    01-run.md … 07-ship.md       七章
  architecture.md                保留；删除英文版
  guides/
    deploy.md                    保留；删除英文版
    upgrade.md                   保留；删除英文版
    troubleshooting.md           保留；删除英文版
    call-another-module.md       并入教程第 2 章后删除
    ai-assistant.md              并入教程第 2 章后删除
    add-queue.md                 并入教程第 3 章后删除
    modules-in-projects.md       拆进 cmd/drugox 的 README 和教程第 6 章后删除
<包>/README.md                    组件参考：统一小节，去掉重复；删除英文版
cmd/drugox/README.md             命令行参考；删除英文版
templates/README.md              写给贡献者；删除英文版
templates/guides/*.md            示例的运行步骤，渲染进生成项目的 README，e2e 照着测；中英文都保留，不改
```

和 Drupal 文档的对应关系：

| Drupal | drugox |
| --- | --- |
| Drupal User Guide | `docs/tutorial/` |
| Understanding Drupal | `docs/architecture.md` |
| Develop：Creating modules | 教程第 2 章，加上 `app` README 的“模块”一节 |
| Drupal APIs | 各包的 README |
| api.drupal.org | pkg.go.dev：doc 注释和 Example |
| Wiki 里的 Administering、Upgrading、Troubleshooting | `docs/guides/` 下的三篇 |
| Evaluator Guide、Glossary、Videos、Drupal 7 | 不做 |

## 2 首页

### 根 README.md（中英文）

1. 一段介绍：保留现有的第一段。
2. 快速开始：保留现有内容。安装、`drugox new --example lite`、运行、curl 各一段。
3. 文档：三行。“学”链接教程，“查”链接 `docs/README.md` 的组件表，“运维”链接部署、升级、排错。
4. 许可证。

“选择运行能力”“图书示例”“开发业务模块”三节删掉。这些内容在 `cmd/drugox` 的 README 里已经都有：运行能力表、示例表、`--with-*` 表。

### docs/README.md（只有中文）

```text
# drugox 文档
## 学：教程        七章，每章一行：示例和学到的能力
## 查：组件参考     表：组件 | 管什么，用现有的“组件参考”表，再加上 cmd/drugox
## 运维            部署、升级、排错
## 原理            架构；各组件的“不做的事”
## 贡献            AGENTS.md、templates
```

现在那六张按要做的事排的大表（共 103 行）删掉。找东西靠教程目录和组件表。

## 3 教程

### 每篇的格式

格式照 Drupal User Guide，去掉其中的“视频”和“其他资源”：

```text
# 第 N 章 标题
切换行
一句话：这章做什么
## 目标
## 前提
## 步骤
## 进一步了解
## 相关概念
上一章 · 下一章
```

- 步骤要编号，每步只做一个动作，写出命令和预期结果。
- 示例的运行步骤已经写在 `templates/guides/<示例>.md` 里，会渲染进生成项目的 README，e2e 也照着测，所以教程里不再抄一遍。示例章的“步骤”只有四步：生成项目，照项目 README 的“示例”一节跑一遍，读代码，把学到的用到自己的模块上。
- 讲原理只写一两句，细节链接到组件参考。英文教程链接到的组件参考是中文的。

### README.md：前言和目录

- 写给谁：会写 Go、要做后端服务的人。
- 贯穿场景：一个图书馆，从登记图书一直做到多馆运营。
- 约定：命令在生成项目的根目录运行；`app` 指 `go run ./cmd/app`；项目的默认语言是 zh-CN。
- 目录：七章，每章写明对应的示例和学到的能力。

### 01-run.md：安装并运行图书馆（示例 lite）

- **目标**：装好 drugox，生成 lite 项目，登记一本书，再通过 HTTP 查到它。
- **前提**：Go 1.27 或更高版本，C 编译器。
- **步骤**：
  1. `go install`；
  2. `drugox new library --example lite`；
  3. `make init`；
  4. `book add` 登记一本书；
  5. `serve`，用 curl 查到这本书；
  6. 再登记一次同一本书，看到报错。
- **进一步了解**：
  - 生成项目的目录：`cmd/app`、`config`、`internal/module`、`migrations`、`translations`、`docs/agent`；
  - 三个部分：drugox 命令行、app、m 开头的组件；
  - `.drugox.yaml` 记下了哪些能力；
  - 换成 MySQL 等数据库：链接 cmd/drugox 的“创建项目”；
  - 提示语用哪种语言。
- **相关概念**：architecture 的“三个部分”和“生成的项目”；app 的“生命周期”。
- **内容来源**：根 README 的快速开始，`templates/guides/lite.md`，cmd/drugox 的“安装”，troubleshooting 的“安装和生成”。

### 02-module.md：写自己的模块：书评 review

- **目标**：用 `module new` 生成书评模块；加上 `book_id` 字段，保存前检查这本书存在；会新建迁移。
- **前提**：第 1 章生成的项目。
- **步骤**：
  1. `module new review`；
  2. 看生成了什么：四层的代码、迁移文件，以及 `main.go` 里的注册；
  3. `make init`；
  4. 用命令行和 HTTP 做一遍增删改查；
  5. 加 `book_id`：改迁移和各层的字段；
  6. 在 service 里调用 book 模块的 `BookUsecase`，在 `Boot` 里接上，注意依赖顺序；
  7. `make check`；
  8. 以后改表结构用 `migrate new`。
- **进一步了解**：
  - 四层的职责：链接 architecture 的“模块内的分层”；
  - `app.Module` 的各字段：链接 app 的“模块”；
  - 模块名、复数、`--no-register`、`--dry-run`、`--with-*`：链接 cmd/drugox；
  - 生成的模块不检查重复，要唯一时怎么写，参照 lite 示例里图书的 ISBN；
  - 让 AI 编程助手给模块加功能：把 ai-assistant 那篇约 15 行的全文并进来；
  - 加提示语和 `lang extract`：链接 mlang 和 app 的“翻译”。
- **相关概念**：architecture；app 的“模块依赖”。
- **内容来源**：call-another-module（主体），根 README 的“开发业务模块”，modules-in-projects 讲命名的部分，ai-assistant。

### 03-queue.md：批量导入：消息队列（示例 queue）

- **目标**：弄清一条消息怎么发送、怎么消费、失败后怎么重试和进死信、怎么重放；给自己的模块加上队列。
- **前提**：第 1 章。队列用数据库做后端，不用装 Kafka。
- **步骤**：
  1. `drugox new --example queue`；
  2. 照项目 README 的“示例：queue”跑一遍；
  3. 读代码：发送、消费者注册（`Consumers` 和 `entry/consumer.go`）、按 ISBN 做幂等、配置里的 topic、producer 和 consumer；
  4. 给自己的模块加队列：用 `--with-queue`，或者照 add-queue 那篇手工加（把那篇并进来）。
- **进一步了解**：
  - `attempts`、`backoff`、`on_exhausted`：链接 mqueue 的“失败处理”；
  - 分区数和消费者进程数的关系：链接 deploy 的“进程”；
  - 换成 Kafka：链接 mqueue 的“驱动”；
  - 为什么 `serve` 进程不消费消息。
- **相关概念**：mqueue 的“对象”。
- **内容来源**：`templates/guides/queue.md`（只链接），add-queue，根 README 讲 `--with-queue` 的部分。

### 04-transactions.md：借阅：事务、并发和缓存（示例 standard）

- **目标**：在一个事务里改多张表；两个人同时借最后一册时只有一个成功；事务提交后再删缓存。
- **步骤**：
  1. 生成 standard 项目；
  2. 照项目 README 跑一遍，包括并发借书和 `fail_return` 演练；
  3. 读代码：`lending/data` 里事务的写法、防止超借的条件更新、删缓存的时机；
  4. 在自己的模块里加缓存：`--cache memory` 或 `redis`，以及 `Remember`。
- **进一步了解**：
  - 事务：链接 mdb；
  - bin 和防击穿：链接 mcache 的“Remember”；
  - 多个实例时要用 Redis 缓存：链接 deploy 的“多实例”。
- **内容来源**：`templates/guides/standard.md`。

### 05-outbox.md：可借提醒：发件箱和后台任务（示例 plus）

- **目标**：写库和发消息都不丢；同一条消息投递多次也不重复通知；用任务补发没发出去的事件。
- **步骤**：
  1. 生成 plus 项目；
  2. 照项目 README 跑一遍，包括三项演练；
  3. 读代码：发件箱表和事务、`notice:relay` 任务、消费时按读者做幂等；
  4. 给自己的模块加任务：`--with-job`、`job run`，再交给 crontab 或 K8s CronJob 定时执行。
- **进一步了解**：
  - mqueue 为什么不做事务内发送：链接 mqueue 的“不做的事”；
  - 任务：链接 mjob；
  - 定时任务怎么部署：链接 deploy。
- **内容来源**：`templates/guides/plus.md`，根 README 讲 `--with-job` 的部分。

### 06-multitenancy.md：多馆运营：多租户（示例 saas）

- **目标**：每个馆一个库；弄清请求和命令怎么带上租户，缓存和消息怎么按租户隔离；开一个新馆。
- **步骤**：
  1. 生成 saas 项目；
  2. 照项目 README 跑一遍；
  3. 读代码：`Tenancy` 常量、`bizdb` 怎么选库、mtenant 中间件的配置、`bizdb.TenantID` 的规则；
  4. 开新馆：建库、执行迁移；
  5. 自己的模块选哪种多租户：对比 `--with-tenant-rows` 和 `--with-tenant-dbs`，以及 `rows()` 的规则。
- **进一步了解**：
  - 请求里的租户只是客户端选的，鉴权时要核对：链接 mtenant 的“业务自己确定的租户”；
  - 租户怎么从请求一路走到库：链接 architecture；
  - 新租户的库：链接 deploy。
- **内容来源**：`templates/guides/saas.md`，modules-in-projects 讲多租户的部分，根 README 讲 `--with-tenant-*` 的部分。

### 07-ship.md：上线

- **目标**：把图书馆项目打成镜像，在本机按生产环境的顺序跑起来。
- **步骤**：
  1. `make docker-build`；
  2. `docker run` 依次执行 `config check`、`migrate up`、`queue topic create`、`queue consumer create`；
  3. 运行 `serve` 和消费者；
  4. 访问健康检查的地址；
  5. 发 SIGTERM，看服务优雅关闭。
- **进一步了解**：部署顺序的规则、多实例、只带部分命令的程序（链接 deploy）；升级 drugox（链接 upgrade）；报错（链接 troubleshooting）。
- **注意**：部署的规则只在 deploy 那篇写，这一章只写步骤。e2e 不跑 Docker，这章写完后我手工跑一遍。

## 4 组件参考：各包的 README

各包的 README 已经大多按同一套小节写，统一成下面的顺序：

```text
# <包>
一段话：是什么，加上 import 那一行
## 特点
## 快速开始
## 配置                 有配置段的包才有
## 各个用法小节           按包自己的内容
## 驱动、编写驱动         有驱动的包才有
## 不做的事              有内容才写
## 错误处理
## API 一览
## 测试
```

删掉英文版后，切换语言的那一行也一起删。

| 文件 | 要改什么 |
| --- | --- |
| app | 共 1222 行。“快速开始”里的项目目录和配置和教程重复，缩成最小的能运行的例子；命令行的各小节是参考，保留 |
| mlang | “出错时”改名为“错误处理” |
| mredis | “限制”并入“不做的事” |
| mconfig、mmigrate、mvalid | 现在没有“不做的事”，有内容才加，不硬写 |
| cmd/drugox | 接收 modules-in-projects 的内容：不同数据库下迁移文件怎么命名，模块名的几种写法 |
| templates | 示例表现在有三份（根 README、cmd/drugox、templates），只留 cmd/drugox 那份。templates 里只列各示例模块的代码路径 |
| 全部 | 按下面的“每件事写在哪”，把重复的段落换成链接 |

## 5 每件事写在哪

| 事情 | 唯一写全的地方 | 现在写在几个文件里 |
| --- | --- | --- |
| `drugox new` 的参数（`--db`、`--cache`、`--queue`、`--tenant-dbs`、`--example`） | cmd/drugox 的“创建项目” | `drugox new` 出现在 11 个文件里 |
| 示例列表和各示例补上的能力 | cmd/drugox 的“创建项目” | 3 份表 |
| `module new` 和 `--with-*` | cmd/drugox 的“添加模块和迁移” | `--with-queue` 出现在 7 个文件里 |
| 示例的运行步骤 | `templates/guides/<示例>.md` | 教程只链接，不抄 |
| 租户 ID 的传递（`x-tenant-id`、`--tenant-id`、消息的 header） | architecture 的“租户从请求走到库” | 11 个文件 |
| `rows()` 的规则 | architecture 的“租户从请求走到库” | 2 个文件 |
| 租户中间件的配置 | mtenant | — |
| 部署顺序（`migrate up`、`topic create`、`consumer create`） | deploy 的“部署顺序” | `migrate up` 出现在 9 个文件里 |
| `migrate` 命令的用法 | app 的“migrate status 和 migrate up” | — |
| 迁移文件的命名 | mmigrate 的“迁移文件” | — |
| 队列配置的字段（如 `auto_offset_reset`） | mqueue 的“配置” | 4 个文件 |
| 环境变量的语法 | mconfig 的“环境变量” | — |

其他地方提到这些事时，只写一句话，再链接到写全的地方。

## 6 英文版

- **保留**：`README.en.md`、`docs/tutorial/*.en.md`。`templates/guides/*.en.md` 和项目的 `README.en.md.tmpl` 也保留，生成的项目照旧有中英文两份 README。
- **删除**：`docs/README.en.md`、`docs/architecture.en.md`、`docs/guides/*.en.md`、13 个包的 `README.en.md`、`cmd/drugox/README.en.md`、`templates/README.en.md`，一共 24 份。
- **代码要跟着改**：
  - `docs/docs_test.go`：`paired` 改成只认根目录的 `README.md` 和 `docs/tutorial/` 下的文档。
  - `AGENTS.md`：重写“文档”一节。
  - `cmd/drugox/internal/cli/stack.go`：升级提示的英文原文指向 `docs/guides/upgrade.en.md`，要改成 `upgrade.md`。改完 `go generate`，更新 `translations/zh-CN.toml`，再改 `stack_test.go`。
- **代价**：英文读者只能读根 README 和教程。组件参考是中文的，pkg.go.dev 上的 doc 注释按约定也是中文。

## 7 分批

按“先删、再简化、最后才自动化”的顺序。每批跑一次 `go test ./docs/`，单独提交，只暂存自己改的文件。

1. **约定和删除**：改 AGENTS.md 和 docs_test，删掉 24 份英文版，修 stack.go 的提示。跑 `go test ./docs/ ./cmd/drugox/...`。
2. **首页和搬内容**：改写根 README（中英文）和 `docs/README.md`；根 README 搬走的内容确认 cmd/drugox 的 README 里已经有。
3. **教程前言、第 1 章、第 2 章**（中英文）；删掉 call-another-module、ai-assistant、modules-in-projects。
4. **教程第 3 到 6 章**（中英文）；删掉 add-queue。
5. **教程第 7 章**；各包 README 统一小节、去掉重复。
6. **下一轮**：自动化。

## 8 待确认

1. `docs/README.md` 删掉那六张大表，只留入口。查东西会不会变麻烦？如果审的时候觉得查不到，再加回一张不超过 15 行的“常用任务”表。
2. 教程第 2 章用书评模块 `review` 做例子，沿用 call-another-module 那篇的。还是换一个？
3. 英文读者只剩根 README 和教程，这个代价能接受吗？
