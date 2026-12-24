# 升级 drugox

这篇讲怎么把一个已经生成的项目升级到新版本的 drugox。先记住两点：

- **升级只换框架，不换生成的代码。** `app` 和各组件包随 `go.mod` 里的版本变；项目里生成出来的文件（`Makefile`、`Dockerfile`、配置、`internal/infra/` 下的基础库、各个模块）属于项目，不会跟着变，要不要照新版本改由你决定。
- **0.x 不保证兼容。** drugox 还在 0.x，版本之间（包括同一个 0.y.x 里的版本）配置项、命令和 API 都可能改名或删掉，升级前先看改了什么。

命令在生成项目的根目录运行。

## 版本在哪里

v0.3.1 起生成的项目，`go.mod` 里有两行：

```text
require github.com/qq1060656096/drugox v0.3.0
tool github.com/qq1060656096/drugox/cmd/drugox
```

`tool` 指令让 `go tool drugox` 用的就是 `require` 里的版本，所以在项目里生成模块和迁移，总是和项目依赖的框架一致。全局装的 `drugox` 版本不同时，`module new` 会报错并提示改用 `go tool drugox`。更早生成的项目没有 `tool` 这一行，`go tool drugox` 用不了，先加上：

```bash
go get -tool github.com/qq1060656096/drugox/cmd/drugox@<项目依赖的版本>
```

查看版本：

```bash
go list -m github.com/qq1060656096/drugox   # 项目依赖的版本
go tool drugox version                      # 项目里的命令行，和上面一致
```

## 升级步骤

**1. 看改了什么。** 发布的版本是仓库的 tag，两个版本之间的改动看提交记录，如 `git log v0.3.0..v0.3.1`，提交信息按 Conventional Commits 写，类型后面带 `!` 的（如 `feat(mdb)!:`）是不兼容的改动，升级时逐条看：

```bash
git log --oneline v0.3.0..v0.3.1 | grep '!:'
```

`fix(templates)` 修的是生成的代码，已经生成的项目不会跟着变，要照着自己改。

**2. 换版本。**

```bash
go get github.com/qq1060656096/drugox@v0.3.1
go mod tidy
```

`go tool drugox` 跟着一起换，不用另外装。

**3. 检查。**

```bash
make check                        # 格式、vet、lint、单元测试
go run ./cmd/app config check     # 新版本可能加了配置项、改了校验，不通过时启动也会失败
go run ./cmd/app migrate status   # 数据库的状态，升级本身不加迁移
go run ./cmd/app version          # drugox 一行是新版本
```

用数据库或 Kafka 做队列的项目，再用 `queue topic create --all --dry-run`、`queue consumer list` 看队列的配置是否还对得上；都没问题后启动 `serve` 访问 `/readyz`，并运行一次 `queue consumer run`。

编译不过、配置校验不过时，按错误改项目的代码和配置；改名的地方在提交记录里能找到。

**4. 对照新版本生成的文件（按需）。** 生成的文件不会自动更新。想用新版本的 profile 里的改进（`Makefile` 的新目标、`Dockerfile` 的改动、新的配置写法）时，用新版本的命令行、同样的参数生成一个参照项目，再对比。profile 内嵌在命令行里，所以要运行新版本的 `drugox`，不能只改 `--drugox-version`：

```bash
go run github.com/qq1060656096/drugox/cmd/drugox@v0.3.1 new /tmp/ref --mod-path <本项目的模块路径> --name <本项目的名字> [和本项目相同的 --profile、--db、--cache、--queue、--commands]
diff -ru /tmp/ref/Makefile Makefile
diff -ru /tmp/ref/internal/infra internal/infra
```

不带 `--name` 时项目名取目录名 `ref`，应用名、库名都会不同，对比时满是无关的差别。用到的参数见项目的 `.drugox.yaml`；`--commands` 的列表在 `cmd/app/main.go` 的 `BuiltinCommands` 里。要看新版本生成的模块和旧模块有什么不同，在参照项目里用 `go tool drugox module new` 生成一个同名的模块再对比。只挑需要的改过来，不用整份覆盖。

**5. 框架带来的表结构（按需）。** 用数据库做消息队列后端的项目，队列的表是生成项目时从 `mqueue/database` 复制进 `migrations/queue/` 的迁移。新版本的表结构变了时，不改已经执行过的迁移，新增一个迁移补上差别：

```bash
go tool drugox migrate new mqueue <迁移名> --group queue --driver <数据库>
```

新的表结构在 `mqueue/database/schema/<数据库>.sql`（或者 `database.Schema("<数据库>")`），和项目里的迁移对比着写。

改了列名、主键这类变化（如 v0.3.0 之后 `seq` 改成 `msg_offset`），表里还没消费的消息不能直接带过去，按这个顺序做：停掉生产者（`serve` 和发消息的任务），等消费者把积压处理完（`queue consumer lag` 为 0），停掉消费者，执行新的迁移（删掉旧表、按新结构重建，或者改列名），再 `queue topic create --all`、`queue consumer create --all`，最后用新版本启动。

## 从 v0.3.0 及更早的版本升级

v0.3.0 及更早的项目按当时的 profile（`lite`、`standard` 这样的档位）生成，之后运行能力改用 `--db`、`--cache`、`--queue` 选，现在的 profile 是一份完整的项目，决定带哪些模块（另外 `hello` 没有数据库，`tenant-db` 带多租户）。结构变化大，只换版本编译不过。建议按上面第 4 步用新版本、同样的能力生成一个参照项目，把模块搬过去，再对照下表逐项检查。v0.3.1 和 0.4.x 分支上更早的版本生成的项目不用搬，但表里这几行要看：分组 `business`、`internal/infra/idb`（`bizdb`）、`--example`、`profile: hello` 和 `profile: saas`。

| 改了什么 | 怎么改 |
| --- | --- |
| `go.mod` 没有 `tool` 指令 | `go get -tool github.com/qq1060656096/drugox/cmd/drugox@<新版本>` |
| `.drugox.yaml` 只记了 `profile`，`module new` 报错说项目是 drugox v0.3.0 或更早的版本生成的 | 照参照项目写上 `db`、`cache`、`queue` |
| 共享业务库的分组叫 `business`（v0.3.1 和 0.4.x 分支上更早的版本生成的项目）：配置是 `database.business`，迁移在 `migrations/business/` | 分组改回 `default`（v0.3.0 及更早的项目本来就是它，不用改）：配置里的 `database.business` 改成 `database.default`，目录 `migrations/business/` 改名 `migrations/default/`，项目 `internal/infra/idb`（v0.3.1 是 `bizdb`）里的常量 `Group` 和测试里写的 `"business"` 改成 `"default"`，部署脚本里的 `migrate up --group business` 跟着改。不改时已有的代码照常运行，但新版本的 `module new` 会报 `config/config.yaml has no connections in database.default`：它生成的模块用应用的默认库 `a.DB.MustDefault()`，即 `database.default.default`，迁移放在 `migrations/default/`。已经执行过的迁移不用处理：记录表 `mmigrate_history` 在各自的库里，只记序号，不记分组名（见 [mmigrate：记录表](../../mmigrate/README.md#记录表)），库没换、迁移文件的序号没变，就不会重跑。改完用 `go run ./cmd/app migrate status` 核对：每个库执行到的序号和改名前一样，没有待执行的迁移 |
| 独立库多租户用 `internal/infra/tenantdb` | 换成用 `--profile tenant-db` 生成的参照项目的 `internal/infra/idb`，分租户的模块在 `data` 包声明 `Tenancy` |
| 每个项目都有业务库的入口 `internal/infra/idb`（v0.3.1 叫 `internal/infra/bizdb`），模块的数据层都经过它，`module new` 要求项目里有它 | 现在只有 `--profile tenant-db` 的项目有 `internal/infra/idb`；别的项目和 `module new` 生成的模块不分租户，直接用 `a.DB.MustDefault()`，仓储收 `*gorm.DB`。老项目的这个包和经过它的模块可以留着不动，`bizdb` 也不用改名：`module new` 不再要求项目里有它。新生成的模块的数据层测试用 `<项目>/internal/infra/idbtest`（不分租户，和老项目的 `internal/infra/idb/idbtest` 是两个包），老项目里没有，从参照项目把 `internal/infra/idbtest/` 复制过来；它连数据库用的环境变量是 `IDB_TEST_<数据库>_DSN` |
| 队列配置是 `queue: {connections, topics, consumers}`，失败后转到重试 topic | 照参照项目改成连接列表，每个连接下写 topic、生产者和消费组；次数用完后由 `on_exhausted` 决定进死信还是丢弃，没有重试 topic 了 |
| 数据库队列的表改了列名（`seq` → `msg_offset`、`next_seq` → `next_offset`），消费组 ID 最长 128 | 见上面第 5 步 |
| `queue consumer run`、`queue topic create` 不写名字时处理全部 | 要写名字或者 `--all`，部署脚本、`Makefile` 里的命令跟着改 |
| `app.Module` 的 `Consumers` 返回 `[]mqueue.Consumer`：`Name` 兼作消费组 ID，`Topics` 写订阅的 topic | 改成返回 `[]app.Consumer`，每项写 `Connection`、`GroupID`、`Handler`；订阅的 topic、失败后怎么办写在配置里这个消费组下 |
| `app.Module` 的 `Commands` 是 `func(a *app.App) []*cobra.Command`，模块命令的帮助是英文 | 改成 `func(lctx context.Context, a *app.App) []*cobra.Command`，帮助文字用 `mlang.T(lctx, ...)` 翻译，和自带命令的帮助同一种语言；`idb.Flags` 第一个参数也是 `lctx` |
| `module new` 用 `--profile` 选模板模块、`--dir` 指定目录 | 这两个参数没有了：模块按 `.drugox.yaml` 里的能力生成，总在 `internal/module` 下；要发消息、加清理任务时加 `--with-queue`、`--with-job` |
| v0.3.1 的 `drugox new --example`、`drugox example list` | 改成 `--profile`、`drugox profile list`；示例 `plus` 改名 `standard-queue`，`saas` 改名 `tenant-db`，不带示例的空项目是 profile `empty`（不写 `--profile` 时就是它）。已有项目把 `.drugox.yaml` 里的 `example:` 改成 `profile:`，值也换成新名字，没有这一行的写上 `profile: empty`；这一项只是记录，不改也不影响 `module new` |
| 空项目的 profile 叫 `hello`（0.4.x 分支上更早的版本），项目的 `.drugox.yaml` 里记着 `profile: hello` | 空项目改叫 `empty`，把 `.drugox.yaml` 里的这一行改成 `profile: empty`；命令和脚本里的 `--profile hello` 改成 `--profile empty` 或者去掉。现在的 `hello` 是另一个 profile：只有 HTTP、配置、日志和多语言，没有数据库，不接受 `--db`、`--cache`、`--queue`、`--commands`。`.drugox.yaml` 的这一项只是记录，`module new` 只看 `db` 和 `queue`，不改也能用 |
| 每个租户一个库的图书示例叫 `saas`（v0.3.1 和 0.4.x 分支上更早的版本），项目的 `.drugox.yaml` 里记着 `profile: saas` | 改叫 `tenant-db`：把 `.drugox.yaml` 里的这一行改成 `profile: tenant-db`，命令和脚本里的 `--profile saas` 改成 `--profile tenant-db`。现在的 `saas` 是另一个 profile：SaaS 项目的起点，带租户注册、登录，几家租户合用一个业务库（0.4.x 分支上更早的版本叫 `saas-shard`，用它生成的项目把 `profile: saas-shard` 改成 `profile: saas`）。不改时 `module new` 照常用，但 `cache add`、`queue add` 按这一行找 profile：写着旧的 `saas` 时有几处改动做不了，写着 `saas-shard` 时报错 |
| `module new` 生成的模块和图书示例读详情时先读缓存（`cache.bins.default`），`module new` 要求配置里有这个 bin；`standard`、`standard-queue`、`tenant-db` 默认 `--cache memory` | 生成的模块和示例都直接读库，不用缓存，`module new` 不再检查 `cache.bins.default`，这三个 profile 默认也是 `--cache none`。已有的模块照常用，不用改；新模块要缓存时在自己的 `data` 包里加，写法见 [mcache：Remember](../../mcache/README.md#remember)。`book/stock` 的 `CacheKey`、`Forget` 没有了，借阅模块不再删图书的缓存 |
| 语言协商有 `header` 方式，从自定义请求头 `X-Language` 取语言（配置 `lang.header`） | 这种方式没有了，请求头只认标准的 `Accept-Language`。配置里写了 `lang.header` 的删掉，`lang.negotiation` 里的 `header` 也删掉，否则启动时报错；发 `X-Language` 的调用方改成发 `Accept-Language`，或者用查询参数 `?lang=`、cookie `lang` |
| `module new` 生成的模块和图书示例里，`service` 的方法收的类型以 `Request` 结尾、返回的类型以 `Reply` 结尾（每个方法一对），校验写在 `service`，usecase 收业务对象 | 现在 `service` 的方法收 `XxxInput`、返回 `XxxOutput`（一个资源一个 `<资源>Output`，只要一个 ID 的方法直接收 id，删除只返回 `error`），usecase 收 `XxxParams`、返回业务对象；校验、整理和默认值从 `service` 挪到 `biz`，规则写在 Params 的 `validate` 标签上，新的业务对象用 `biz.NewXxx` 造。这是写法的约定，框架的包没有变：已有的模块照常用，不用跟着改；同一个项目里新生成的模块和老模块写法不同，想统一时照新生成的模块改，各层的约定见项目的 `AGENTS.md`（按上面第 4 步从参照项目对比过来）和[架构概览：模块内的分层](../architecture.md#模块内的分层) |
| 迁移记录在不分组的表 `mmigrate_history` 里；业务库和队列库配成同一个库时，队列的表建不出来（`table mqueue_partitions does not exist`） | 记录表改成按分组记的 `mmigrate_applied`，不用手工改：升级后执行一次 `migrate up`（不带 `--group`），它把旧表的记录搬过去，同库时被跳过的队列迁移这次会执行。旧表留着，确认没问题后可以删。见 [mmigrate：记录表](../../mmigrate/README.md#记录表) |
| SQL Server 上，生成的代码里“已经有就不插入”（`clause.OnConflict` 写 `Columns` 和 `DoNothing`）不生效：重复的消息、重复的订阅报 `Cannot insert duplicate key row`，消息最后进死信；Oracle 上几个请求同时插入同一个值时偶尔报 `ORA-00001` | 升级 drugox 就好，模块不用改。因此进了死信的消息，升级后重放一次 |
| `standard-queue`、`tenant-db` 的示例里，重放旧的死信会把后来的新订阅也结束掉；同一位读者同时订阅会有几条在等的订阅 | 新生成的项目已经改了。已有的项目照新生成的参照项目改 `internal/module/notice`：`subscriptions` 加 `closed_id` 列和唯一索引 `uk_subscriptions_waiting`，`notice_outbox` 加 `last_subscription_id` 列（各写一个新迁移），再照着改 `data`、`biz`、`service`。换上新代码之前，先用旧版本把手上的消息处理完：执行 `job run notice:relay` 发出发件箱里的，再让消费者消费到 `queue consumer lag` 的 `LAG` 都是 0。发件箱一定要先发完：没发的旧记录加列后 `last_subscription_id` 是 0，表示还书时没人在等，新代码发出去谁也不通知，也不进死信。队列里的旧消息没有这一项，新代码遇到时让它进死信，不会当成已经通知。已经在死信里的不用重放：没通知到的读者的订阅还在等，下一次还书时会收到通知 |
| SQLite 的连接串是 `...?_journal_mode=WAL&_busy_timeout=5000`，两个进程同时写时偶尔报 `database is locked` | `config/config.yaml` 里业务库的连接串（`tenant-db` 的项目还有每个租户库的）后面加 `&_txlock=immediate`，`internal/infra/idbtest/sqlite.go` 里的也加上；队列库的不用改。见[常见问题](troubleshooting.md#sqlite-报-database-is-locked接口偶尔返回-500) |
| `module new --consume` 生成的事件的 `id` 是字符串，订阅本项目里 `--with-queue` 的模块发的新建事件时每条消息都解码失败、进死信 | 把 `service/event.go` 里事件的 `ID` 改成 `uint64`，测试里的 `ID: "7"` 改成 `ID: 7`；新版本生成时会自己选数字。已经进死信的消息用 `queue dead-letter replay` 重新处理 |
| `drugox new --tenant-dbs`、`module new --with-tenant-rows`、`--with-tenant-dbs` | 这三个参数没有了，`.drugox.yaml` 里的 `tenant_dbs` 也不再读，可以删掉。已有的分租户模块照常用；新模块生成出来不分租户、不经过 `idb`，要分时手工改，要租户库的新项目从 `--profile tenant-db` 开始，见[教程第 6 章](../tutorial/06-multitenancy.md) |
| 用 `mtenant.IDFromContext` 取租户，用 `mtenant.Credential`、`mtenant.Host` 识别租户 | 这三个没有了：取租户用 `mtenant.ID`（整数 ID 用 `mtenant.IDInt64`），没有租户时返回 `mtenant.ErrNotFound`；登录凭证、自定义域名里的租户由自己的中间件用 `mtenant.WithID` 放进 ctx，写法见 [mtenant：业务自己确定的租户](../../mtenant/README.md#业务自己确定的租户) |
| 租户识别失败时 HTTP 400 的 `detail` 都是 `Invalid or missing tenant` | 拆成没有租户时的 `Missing tenant` 和 ID 不合法时的 `Invalid tenant ID`，按这段文字判断的客户端跟着改 |
| `app.New` 把 `slog` 的默认 logger 设成 `app` 通道，`mhttpx.WriteError` 记的 5xx 在 `app` 通道 | `New` 不再改默认 logger，5xx 记在 `http` 通道；代码里 `slog.Info` 这类全局调用要写进配置的输出时，自己调用 `slog.SetDefault(a.Log.Slog())` |
| Oracle 的表名、列名加了引号（小写） | 新版本不加引号，按大写的名字找表，包括迁移记录表 `MMIGRATE_HISTORY`。升级前把老表和列改成大写（如 `ALTER TABLE "books" RENAME TO BOOKS`、`ALTER TABLE BOOKS RENAME COLUMN "title" TO TITLE`），`"mmigrate_history"` 也要改；不改时 `migrate up` 找不到记录表，会从第一个迁移重新执行 |

## 升级全局的 drugox

全局的 `drugox` 只用来创建新项目，新项目依赖它自己的版本：

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
drugox version
```

创建项目时要依赖别的版本，用 `drugox new --drugox-version <版本>`。已有的项目不受全局命令影响，在项目里一直用 `go tool drugox`。
