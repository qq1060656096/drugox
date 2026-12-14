# drugox-queue 开发规范

本项目以 `internal/module/book` 演示图书批量导入。HTTP 和命令行只负责提交，消费组 `book.importer` 在单独的进程中校验和入库。无需 MySQL、Redis 或 Kafka。

业务库 `runtime/app.db` 和队列库 `runtime/queue.db` 均用 SQLite。编译要开 cgo、需要 C 编译器；部署时在目标平台上编译或使用 Docker 镜像。`serve` 和 `queue consumer run` 两个进程在同一台机器上共用 `runtime/`，持久化整个目录，不能只复制活动的库文件而丢弃 WAL。

## 常用命令

```bash
cp .env.example .env   # 第一次运行前：本地环境变量（.env 不提交）
make migrate           # 建 runtime/ 目录，执行迁移建业务表和队列表，再建配置里声明的 topic 和消费组；改了迁移、topic 或消费组后再执行
make run               # 热重载运行 HTTP 服务（air），默认监听 :8080
make consumer          # 另开一个终端：运行消费者，Ctrl-C 停止；不热重载，改了代码后重新执行
make migrate-status    # 看迁移状态
make test              # 单元测试（需要 cgo）
make check             # 提交前检查：格式 + vet + lint + 单元测试
make build             # 编译到 bin/
make lang              # 从源码提取待翻译文本，更新翻译文件
make docker-build      # 构建生产镜像
make help              # 列出所有 make 目标
```

Makefile 开头 `export CGO_ENABLED := 1`：没有 C 编译器时编译直接报错，不会编出打开数据库才失败的程序。

应用自带的命令行（`go run ./cmd/app <命令>`，编译后是 `bin/drugox-queue <命令>`）：

```bash
book import [file]          # 从文件或标准输入读取 1～100 本书的 JSON 数组，返回入队数量
book list                   # 分页查看已入库的图书，--page 和 --size 指定分页
book get <id>               # 读取已入库的图书
serve                       # 启动 HTTP 服务，收到 SIGINT、SIGTERM 后优雅关闭；不运行消费者
config check                # 加载并校验配置，打印生效的配置（敏感值打码）
module list                 # 按注册顺序列出模块、它们依赖的模块和加的命令
route list                  # 启动应用（不启动 HTTP），按路径列出所有路由和注册它们的模块
job list                    # 按模块注册顺序列出所有模块的任务（app.Module 的 Jobs），名字是 <模块名>:<任务名>
job run <名字>              # 启动应用（不启动 HTTP），执行一次任务；给 crontab、K8s CronJob 调用，失败时退出码非零
migrate up                  # 执行还没执行的迁移（make migrate 调用的就是它）；migrate status 看状态
queue topic list            # 列出配置里的 topic 和它们在库里的状态（ok、missing、分区数不一致）
queue topic create --all    # 建出库里还没有的 topic，已有的不动，可以每次部署都执行；只建一部分时把 --all 换成 topic 名
queue consumer list         # 列出配置里的消费组和它们用到的 topic
queue consumer create --all # 给还没有起始位置的消费组（连同死信消费组）定下起始位置，已有的不动，可以每次部署都执行
queue consumer lag          # 各消费组在每个分区上的积压
queue consumer run --all    # 运行所有消费组的消费者，只运行一部分时把 --all 换成 group_id；收到 SIGINT、SIGTERM 后处理完手上的消息再退出
queue dead-letter list      # 各消费组还没处理的死信条数
queue dead-letter show      # 查看死信，如 queue dead-letter show book.importer --limit 20
queue dead-letter replay    # 在当前进程里用处理函数重新处理死信，如 queue dead-letter replay book.importer --limit 1
queue dead-letter skip      # 跳过死信，只移动游标
lang extract                # 提取待翻译文本（make lang 调用的就是它）
version                     # 打印应用、drugox 和 Go 的版本
```

全局参数 `--config`（默认 `config/config.yaml`）、`--env-file`（默认 `.env`，不存在时忽略）。配置文件、`.env`、`translations/`、`runtime/` 都相对当前目录，命令要在项目根目录执行。

自带命令的帮助、提示和报错有中英文两种，按环境变量 `DRUGOX_LANG`（`en`、`zh-CN`）、`drugox lang set` 保存的默认语言、系统语言的顺序决定，都没有时是英语；表格和模块的命令不受影响，脚本、CI 里要固定用英语时设 `DRUGOX_LANG=en`。

## 目录结构

```
cmd/app/main.go                 入口：options() 里注册所有模块（Modules）和迁移（Migrations），空导入 SQLite 驱动，app.Main 执行命令行
cmd/app/main_test.go            冒烟测试：在临时目录里建表、建 topic 和消费组，验证批量发送、积压、消费、去重、死信和读写
config/config.yaml              配置（提交）：database 段配置业务和队列两个 SQLite 库，queue 段配置连接 main 和它的 topic、生产者、消费组
.env.example                    环境变量示例（提交），复制成 .env 使用（不提交）
.drugox.yaml                    drugox new 写入：记录生成项目用的 profile，drugox module new 按它选样板（提交）
migrations/embed.go             把迁移文件嵌入程序（migrations.FS）
migrations/embed_test.go        单元测试：迁移文件符合 mmigrate 的规则（mmigrate.Check），不用连数据库
migrations/default/             default 分组的迁移：000001 建图书表，新增业务模块的迁移放在这里
migrations/queue/               queue 分组的迁移：000001 建消息队列的表（模块 mqueue，驱动 sqlite）
internal/infra/<用途>/          可选：多个模块共用的项目级基础设施，见「约定」
internal/module/<模块>/         业务模块，一个模块一个目录
internal/module/book/           图书批量导入，唯一的示例模块
  module.go                     Boot 里取生产者组装服务，注册 HTTP、CLI 和消费者；队列里用到的名字都定义在这里
  module_test.go                检查批量发送、消费消息格式、错误分类和请求校验
  entry/http.go                 POST /books/import，查询、更新书名和删除图书
  entry/cmd.go                  book import、book list、book get
  entry/consumer.go             book.importer 的处理函数，解码或校验失败时返回 mqueue.Permanent
  service/book.go               提交时只检查批次大小，在消费者中逐本校验 ISBN-13 和书名
  biz/book.go                   领域对象、ISBN 规范化、仓储与发布接口
  data/book.go                  用 GORM 存取 SQLite；ISBN 唯一冲突时不改写原记录
  data/publisher.go             每本书一条消息，整批用生产者同步调用一次 Send
  translations/zh-CN.toml       本模块的中文翻译
translations/                   可选：项目级翻译，放模块外的文本，可以覆盖 drugox 和模块的翻译
runtime/app.db                  业务的 SQLite 库文件（不提交），还有 -wal、-shm 两个文件
runtime/queue.db                队列的 SQLite 库文件（不提交），还有 -wal、-shm 两个文件
```

内置的 HTTP 地址：`/healthz`（进程活着就返回 200）、`/readyz`（检查业务库和队列库，失败返回 503），不要对公网开放。

## 新增模块

1. 运行 `drugox module new <名字>`，从 CLI 内嵌的 `lite` 引用 `internal/module/article` 样板生成普通 CRUD 模块和 `migrations/default/` 下的 SQLite 迁移。保持 `entry → service → biz ← data` 的依赖方向，数据库读写要传入调用方的 context。名字只用小写字母、数字、下划线，例如 `order_item`。
2. 在 `cmd/app/main.go` 的 `options()` 里，`Modules` 加上 `<名字>.Module()`，执行 `make migrate` 建表。模块按注册顺序启动。模块用到别的模块时，在 `Requires` 里写上被依赖的模块名，并把被依赖的模块注册在前面，否则启动时报错。
3. 模块需要配置时，在 `config/config.yaml` 加一个和模块同名的顶层段，在模块的 `Boot` 里用 `a.Config.Decode("<名字>", &cfg)` 解码。顶层段只能是 drugox 的核心段和已注册的模块名，拼错会启动失败。
4. 要用队列时照 `internal/module/book` 加上发送和消费者，见「消息队列」。
5. 写测试，`make check` 通过后再提交。

保留 `.drugox.yaml` 中的 `profile: queue`。样板不是项目内的 `book`：配置里的每个消费组都要有处理函数，新模块默认不带消费者，也不复制队列迁移。

`app.Module` 的字段：`Name`（模块名，也是配置段名和建议的日志通道名）、`Requires`（依赖的模块名，必须注册在本模块前面）、`Translations`（嵌入的翻译目录，先 `fs.Sub` 到 `translations`）、`Boot`（启动时组装服务）、`Routes`（注册路由，拿到的是本模块独立的路由分组）、`Shutdown`（关闭时释放资源）、`Commands`（模块自己的子命令）、`Jobs`（模块的任务：跑完就结束，由系统定时任务调用 `job run <模块名>:<任务名>` 执行）、`Consumers`（注册模块的消费者，由 `queue consumer run` 运行，见「消息队列」）。

## 消息队列

队列按 Kafka 的语义设计：业务代码用生产者往 topic 发送消息，消费者在单独的 `queue consumer run` 进程里一条条处理。本项目的 `queue` 段只有一个连接 `main`，后端是 mqueue 的 database 驱动，消息、消费组的位置都存在 `runtime/queue.db` 里。完整说明见 [mqueue](https://pkg.go.dev/github.com/qq1060656096/drugox/mqueue)。

| 名字 | 是什么 |
| --- | --- |
| `main` | 连接 |
| `book` | 生产者，发送导入请求 |
| `book.import` | 导入请求的 topic，每本书一条消息 |
| `book.importer` | 消费组，校验并入库 |
| `book.importer.dlq` | `book.importer` 的死信 topic |
| `book.importer.dead-letter` | 死信消费组，记录死信处理到哪里 |

这些名字在 `config/config.yaml` 和 `internal/module/book/module.go` 里一一对应。

### 图书导入约定

- 只在 `book.import` 写入成功后返回已接受的消息数。`202` 不是入库结果，不在 HTTP 进程里启动消费者或另开 goroutine 发送。每本书用去掉空格和连字符后的 ISBN 作 key，消息体是带 `isbn` 和 `title` 的 JSON 对象。
- `book.importer` 逐本校验。格式错误、无效 ISBN-13、去掉首尾空白后为空或超过 200 字符的书名返回 `mqueue.Permanent`，不重试，直接进入 `book.importer.dlq`；数据库错误原样返回，按 `attempts`、`backoff` 原地重试，次数用完后进死信。
- 去重靠业务库 `books.isbn` 唯一约束和 `ON CONFLICT (isbn) DO NOTHING`，不要改成先查再插。更新只改书名，重放不能覆盖用户修改。删除后同一 ISBN 可以再次导入。

### 加一个 topic 和消费者

以 `internal/module/book` 为例，配置项的含义见 `config/config.yaml` 里的注释，每一项都必填：

1. 在 `queue` 段连接 `main` 的 `topics` 里声明 topic：`name`、`partitions`（分区数）、`retention`（保留时间）。死信 topic 也要在这里声明。topic 名只用字母、数字、`.`、`_`、`-`，就是库里的名字。
2. 要发送时，在 `producers` 里加生产者：`name`、`delivery_timeout`。一个模块一个生产者就够了，同一个生产者可以发往这个连接上的任何 topic（死信 topic 除外）。
3. 要消费时，在 `consumers` 里加消费组：`group_id`、`topics`、`auto_offset_reset`、`session_timeout`、`auto_commit_interval`、`handle_timeout`、`attempts`、`backoff`、`on_exhausted`；`on_exhausted` 是 `dead_letter` 时再写 `dead_letter_topic` 和 `dead_letter_group_id`，两者都只给这一个消费组用。配置里的每个消费组都要有模块注册处理函数，多一个少一个都启动失败。
4. `make migrate`：`queue topic create --all` 在库里建出新的 topic，`queue consumer create --all` 给新的消费组定下起始位置。
5. 发送：模块的 `Boot` 里用 `a.Queue.MustConnection("main").MustProducer("<生产者名>")` 取生产者，交给 data 层的发送器；发送用 `Send(ctx, "<topic>", msgs...)`，一次可以发多条 `mqueue.Message{Key, Value}`，返回每条写到的分区和位置。
6. 消费：模块的 `Consumers` 里用 `a.Queue.MustConnection("main").MustConsumer("<group_id>", handler)` 注册处理函数，签名是 `func(ctx context.Context, msg mqueue.TopicMessage) error`。`Consumers` 在 `app.New` 创建队列时调用，这时还没有 `Boot`，只能取日志这类已经创建好的组件；处理函数执行时应用已经 `Boot`。
7. 重新启动 `make run` 和 `make consumer`。

### 处理函数的规则

- **要能重复执行**：投递是至少一次，进程在提交位置前退出时，重启后同一条消息会再处理一次；`Send` 返回错误时消息可能已经写入，重发会产生重复。按业务 ID 判断是否处理过。
- **同一个 key 按顺序处理**：同一个 key 的消息写到同一个分区，一个分区里的消息串行处理。key 为空时轮流写到各个分区。
- **失败的去处**：返回错误时原地再处理，一共处理 `attempts` 次，两次之间等 `backoff`，每次翻倍；次数用完后按 `on_exhausted` 进死信 topic 或丢弃。返回 `mqueue.Permanent(err)` 时不再重试，直接按 `on_exhausted` 处理。panic 当作一次失败。原地重试期间这个分区后面的消息要等着，`attempts` 和 `backoff` 不要配得太大。
- **超时**：处理函数的 ctx 带 `handle_timeout` 的截止时间，调用外部服务、查库都要用这个 ctx。
- **日志**：处理函数的 ctx 里带着 `group_id`、`topic`、`partition`、`offset`、`attempt`，用 `InfoContext(ctx, ...)` 这类带 ctx 的方法记日志时自动带上。队列自己的日志在 `queue` 通道。
- `group_id` 上线后不要改，改名相当于换成一个新的消费组，会按 `auto_offset_reset` 重新开始读。

### 死信

进死信的消息不删除，按死信 topic 的 `retention` 过期。死信消费组在死信 topic 上提交的位置是游标，之前的处理过，之后的还没处理：

```bash
go run ./cmd/app queue dead-letter list                                       # 各消费组还没处理的死信条数
go run ./cmd/app queue dead-letter show book.importer --limit 20             # 还没处理的前 20 条，带错误信息
go run ./cmd/app queue dead-letter replay book.importer --limit 1            # 改好代码后先重新处理一条看看
go run ./cmd/app queue dead-letter replay book.importer --all
go run ./cmd/app queue dead-letter skip book.importer --limit 1              # 跳过，不处理
```

`replay` 启动应用（不启动 HTTP），在当前进程里把死信一条条交给 `book.importer` 的处理函数，不往任何 topic 写消息，不需要消费者在运行。处理函数还是失败时停在这一条上，报出它的分区、位置和错误，这条和它后面的仍然待处理；不原地重试，也不再写一条新的死信。同一个消费组的死信同一时间只让一个人处理。

无效书号的死信原样重放还是会失败：改正数据后重新提交，再用 `skip` 跳过原来的死信。

### 部署

- 发布顺序：`migrate up` → `queue topic create --all` → `queue consumer create --all` → 启动 `serve` 和 `queue consumer run --all`。前三步只从一个地方执行，不要写进每个进程的启动命令。
- `serve` 不运行消费者，`queue consumer run` 是单独的常驻进程（单独的容器或 systemd 服务），两个进程都要在同一台机器上，库文件所在的 `runtime/` 挂同一个 volume，不要放在 NFS 等网络文件系统上。
- 停止 `queue consumer run` 时发 SIGTERM，它会处理完手上的消息、提交后再退出，最多等 `handle_timeout`；容器编排里的停止等待时间要比它长。
- 进程直接挂掉时，它持有的分区要等 `session_timeout` 过后才会被重新运行的实例接手。

## 约定

- 处理器写成 `func(w http.ResponseWriter, r *http.Request) error`，用 `mhttpx.Handle` 包装后注册路由，成功时用 `mhttpx.WriteJSON` 写响应。HTTP 处理器调用 service，不直接访问队列或数据库。
- 图书模块的处理器按动作命名，如 `get`、`list`、`importBooks`、`update`、`delete`。HTTP 和 CLI 共用 service 的输入输出与校验规则。
- 错误用 `mhttpx` 的错误类型直接 `return`，响应是 RFC 9457 的 problem JSON：
  - `mhttpx.BadRequest`、`mhttpx.NotFound`、`mhttpx.Conflict` 等返回对应状态码，说明用 `mlang.T` 翻译；
  - 用 `mhttpx.ReadJSON` 解析请求体，在 service 里用 `mvalid.Validate` 校验，批次大小或更新输入不合法响应 422；
  - 其他错误原样返回，响应 500，错误详情只写日志，不返回给客户端。
- 接口定义在使用方，例如 `biz.BookRepo` 和 `biz.ImportQueue` 由 data 层实现，测试里用假的生产者记录发送批次。
- 多个模块共用的项目级代码（如第三方服务的客户端）放在 `internal/infra/<用途>/`，子包按用途命名，如 `internal/infra/sms`；不要建 common、util、platform 这类看名字不知道放什么的包。drugox 已经提供的直接用，不要再包一层，如发送消息直接用 `a.Queue.MustConnection(...).MustProducer(...)`。没有共用代码时不建 `internal/infra`。
- 界面文本（响应里给人看的文字）用 `mlang.T` 翻译；同一原文需要按语境区分译文时用 `mlang.TC`，按数量区分单复数时用 `mlang.FormatPlural`。英文原文（含单数和复数形式）和 `mlang.TC` 的语境参数必须是字符串字面量。占位符写成 `{{.Name}}`，数据用 `map[string]any{"Name": name}` 传入。
- 日志用 `a.Log.Channel("<模块名>")` 取 logger，记录时用 `InfoContext(ctx, ...)` 这类带 ctx 的方法，日志会自动带上 request_id，在消费者里会带上消息的位置。
- 代码注释用中文；导出的标识符都要有以名字开头的注释；错误信息字符串用英文、小写开头、不带句号。
- 测试表驱动，断言用 testify；处理器用 `httptest` 测，处理函数直接调用，参考 `internal/module/book/module_test.go`和 `cmd/app/main_test.go`。数据库和队列测试使用临时库，不要读写开发数据。
- 提交前 `make check`。

## 表结构

迁移用 drugox 的 [mmigrate](https://pkg.go.dev/github.com/qq1060656096/drugox/mmigrate) 管理，只能往前：

- 迁移文件放在 `migrations/<分组>/`，分组是 `database` 配置里的分组，本项目用 `default` 存业务数据、`queue` 存队列数据。文件名是 `<序号>_<日期>_<名字>.<模块>.<驱动>.sql`，每个分组一条序号线。
- `migrations/queue/000001_*` 建消息队列的表，内容是 drugox 的 `mqueue/database` 包 `Schema("sqlite")` 返回的 SQL；queue 段连接 `main` 的 `database_group` 指向这个分组。已经执行过的迁移不要改；drugox 升级后队列的表结构有变化时，按它的说明新增一个迁移。
- 业务迁移用 `drugox migrate new <模块> <名字> --driver sqlite`，队列迁移另加 `--group queue`。用 `make migrate` 执行两个分组的迁移，再创建 topic 和消费组。执行过的迁移记在库里的 `mmigrate_history` 表，不会再执行。

## 更新翻译

1. 代码里写英文原文：`mlang.T(ctx, "Record not found")`。
2. 执行 `make lang`：扫描源码（跳过测试文件），模块里的文本写进 `internal/module/<模块>/translations/<语言>.toml`，模块外的写进 `translations/<语言>.toml`；已有的翻译保留，新文本写空值占位。目标语言是配置 `lang.languages` 里除源语言外的语言。
3. 在 TOML 文件里填上译文，空值视为没翻译，显示原文：

   ```toml
   ["Record not found"]
   other = "记录不存在"
   ```

`make lang` 会重写整个翻译文件，文件里的注释不会保留。改了原文就是一条新消息，要重新翻译。

请求的语言按这个顺序协商，都没有时用 `lang.default_language`：查询参数 `?lang=zh-CN` → cookie `lang` → 请求头 `X-Language` → `Accept-Language`。

## drugox 文档

各包的完整文档：<https://pkg.go.dev/github.com/qq1060656096/drugox>

- [app](https://pkg.go.dev/github.com/qq1060656096/drugox/app)：应用内核、模块、生命周期、配置段、命令行
- [mqueue](https://pkg.go.dev/github.com/qq1060656096/drugox/mqueue)：消息队列：连接、生产者、消费者、配置、投递保证、失败处理、死信、database 驱动
- [mhttpx](https://pkg.go.dev/github.com/qq1060656096/drugox/mhttpx)：处理器写法、RFC 9457 错误、请求体解析、中间件、鉴权接口
- [mvalid](https://pkg.go.dev/github.com/qq1060656096/drugox/mvalid)：按 validate 标签校验、校验提示语的翻译
- [mlang](https://pkg.go.dev/github.com/qq1060656096/drugox/mlang)：翻译、带语境的翻译、复数、语言协商
- [mmigrate](https://pkg.go.dev/github.com/qq1060656096/drugox/mmigrate)：迁移文件的规则、执行和状态
- [mconfig](https://pkg.go.dev/github.com/qq1060656096/drugox/mconfig)：配置文件、`.env` 和 `${VAR}` 展开
- [mlog](https://pkg.go.dev/github.com/qq1060656096/drugox/mlog)：日志通道和输出
- [mjob](https://pkg.go.dev/github.com/qq1060656096/drugox/mjob)：模块的任务、任务日志、不做调度和加锁
