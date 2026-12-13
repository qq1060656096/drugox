# drugox-queue 开发规范

本项目在 lite 的文章增删改查基础上增加消息队列。`internal/module/article` 是业务样板，直接读写 SQLite，不用缓存或队列。`internal/module/webhook` 独立演示收发消息。无需 MySQL、Redis 或 Kafka。

业务库 `runtime/app.db` 和队列库 `runtime/queue.db` 均用 SQLite。编译要开 cgo、需要 C 编译器；部署时在目标平台上编译或使用 Docker 镜像。`serve` 和 `queue consumer run` 两个进程在同一台机器上共用 `runtime/`，持久化整个目录，不能只复制活动的库文件而丢弃 WAL。

## 常用命令

```bash
cp .env.example .env   # 第一次运行前：本地环境变量（.env 不提交）
make migrate           # 建 runtime/ 目录，执行迁移建业务表和队列表，再建配置里声明的 topic；改了迁移或 topic 后再执行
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
serve                       # 启动 HTTP 服务，收到 SIGINT、SIGTERM 后优雅关闭；不运行消费者
config check                # 加载并校验配置，打印生效的配置（敏感值打码）
module list                 # 按注册顺序列出模块、它们依赖的模块和加的命令
route list                  # 启动应用（不启动 HTTP），按路径列出所有路由和注册它们的模块
job list                    # 按模块注册顺序列出所有模块的任务（app.Module 的 Jobs），名字是 <模块名>:<任务名>
job run <名字>              # 启动应用（不启动 HTTP），执行一次任务；给 crontab、K8s CronJob 调用，失败时退出码非零
migrate up                  # 执行还没执行的迁移（make migrate 调用的就是它）；migrate status 看状态
queue topic list            # 列出配置里的 topic 和它们在库里的状态（ok、missing、分区数不一致）
queue topic create          # 建出库里还没有的 topic，已有的不动，可以每次部署都执行
queue consumer list         # 列出模块注册的消费者和它们用到的 topic
queue consumer lag          # 各消费者在每个分区上的积压
queue consumer run          # 运行消费者（默认所有），收到 SIGINT、SIGTERM 后处理完手上的消息再退出
queue dead-letter list      # 各消费者还没处理的死信条数
queue dead-letter show      # 查看死信，如 queue dead-letter show webhook_process --limit 20
queue dead-letter replay    # 重新处理死信，如 queue dead-letter replay webhook_process --limit 1
queue dead-letter skip      # 跳过死信，只移动游标
lang extract                # 提取待翻译文本（make lang 调用的就是它）
version                     # 打印应用、drugox 和 Go 的版本
```

全局参数 `--config`（默认 `config/config.yaml`）、`--env-file`（默认 `.env`，不存在时忽略）。配置文件、`.env`、`translations/`、`runtime/` 都相对当前目录，命令要在项目根目录执行。

## 目录结构

```
cmd/app/main.go                 入口：options() 里注册所有模块（Modules）和迁移（Migrations），空导入 SQLite 驱动，app.Main 执行命令行
cmd/app/main_test.go            冒烟测试：在临时目录里建表、建 topic，命令行创建文章后通过 HTTP 读取，再运行消费者处理 webhook
config/config.yaml              配置（提交）：database 段配置业务和队列两个 SQLite 库，queue 段声明 topic 和消费者
.env.example                    环境变量示例（提交），复制成 .env 使用（不提交）
.drugox.yaml                    drugox new 写入：记录生成项目用的 profile，drugox module new 按它选样板（提交）
migrations/embed.go             把迁移文件嵌入程序（migrations.FS）
migrations/embed_test.go        单元测试：迁移文件符合 mmigrate 的规则（mmigrate.Check），不用连数据库
migrations/default/             default 分组的迁移：000001 建文章表，新增业务模块的迁移放在这里
migrations/queue/               queue 分组的迁移：000001 建消息队列的表（模块 mqueue，驱动 sqlite）
internal/infra/<用途>/          可选：多个模块共用的项目级基础设施，见「约定」
internal/module/<模块>/         业务模块，一个模块一个目录
internal/module/article/        文章增删改查，也是 drugox module new 的样板，不用队列
  module.go                     Module()：Boot 里取 a.DB.MustDefault() 组装服务，注册路由和命令
  entry/                        HTTP 和命令行入口
  service/                      共用的输入输出类型、校验和业务调用
  biz/                          业务对象、规则和存取接口
  data/                         用 GORM 实现存取接口，读写 SQLite
  translations/zh-CN.toml       本模块的中文翻译
internal/module/webhook/        队列的示例模块：POST /webhooks/{source} 发送消息，消费者 webhook_process 处理
  module.go                     Module()：Boot 里取 topic，Routes 注册接口，Consumers 返回消费者
  handler.go                    处理器：请求体原样发送到 topic webhook_received，返回 202
  handler_test.go               处理器测试：用假的 topic 记录发送的消息
  consumer.go                   消费者的处理函数：不是 JSON 时返回 mqueue.Permanent，直接进死信
  consumer_test.go              处理函数测试
  translations/zh-CN.toml       本模块的中文翻译
translations/                   可选：项目级翻译，放模块外的文本，可以覆盖 drugox 和模块的翻译
runtime/app.db                  业务的 SQLite 库文件（不提交），还有 -wal、-shm 两个文件
runtime/queue.db                队列的 SQLite 库文件（不提交），还有 -wal、-shm 两个文件
```

内置的 HTTP 地址：`/healthz`（进程活着就返回 200）、`/readyz`（检查业务库和队列库，失败返回 503），不要对公网开放。

## 新增模块

1. 运行 `drugox module new <名字>`，以 `internal/module/article` 为样板生成模块和 `migrations/default/` 下的 SQLite 迁移。保持 `entry → service → biz ← data` 的依赖方向，数据库读写要传入调用方的 context。名字只用小写字母、数字、下划线，例如 `order_item`。
2. 在 `cmd/app/main.go` 的 `options()` 里，`Modules` 加上 `<名字>.Module()`，执行 `make migrate` 建表。模块按注册顺序启动。模块用到别的模块时，在 `Requires` 里写上被依赖的模块名，并把被依赖的模块注册在前面，否则启动时报错。
3. 模块需要配置时，在 `config/config.yaml` 加一个和模块同名的顶层段，在模块的 `Boot` 里用 `a.Config.Decode("<名字>", &cfg)` 解码。顶层段只能是 drugox 的核心段和已注册的模块名，拼错会启动失败。
4. 要用队列时照 `internal/module/webhook` 加上发送和消费者，见「消息队列」。
5. 写测试，`make check` 通过后再提交。

样板不用队列是有意的：消费者和 topic 都要在配置里声明，样板里带着它们的话，生成的新模块在配置里没有对应的项，应用会启动失败。

`app.Module` 的字段：`Name`（模块名，也是配置段名和建议的日志通道名）、`Requires`（依赖的模块名，必须注册在本模块前面）、`Translations`（嵌入的翻译目录，先 `fs.Sub` 到 `translations`）、`Boot`（启动时组装服务）、`Routes`（注册路由，拿到的是本模块独立的路由分组）、`Shutdown`（关闭时释放资源）、`Commands`（模块自己的子命令）、`Jobs`（模块的任务：跑完就结束，由系统定时任务调用 `job run <模块名>:<任务名>` 执行）、`Consumers`（模块的消费者，由 `queue consumer run` 运行，见「消息队列」）。

## 消息队列

队列按 Kafka 的语义设计：业务代码往 topic 发送消息，消费者在单独的 `queue consumer run` 进程里一条条处理。本项目的后端是 mqueue 的 database 驱动，消息、消费组的位置都存在 `runtime/queue.db` 里。完整说明见 [mqueue](https://pkg.go.dev/github.com/qq1060656096/drugox/mqueue)。

### 加一个 topic 和消费者

以 `internal/module/webhook` 为例：

1. 在 `config/config.yaml` 的 `queue.topics` 里声明 topic：`connection`（`default`）、`partitions`（分区数）、`retention`（保留时间）。消费者的重试 topic、死信 topic 也要在这里声明。topic 名只用小写字母、数字、下划线，就是库里的名字。
2. 在 `queue.consumers` 里加消费者：名字和代码里的 `mqueue.Consumer.Name` 一致，写上 `dead_letter_topic`（`""` 表示不要死信、最后还失败的消息丢弃），需要时写 `retry`（每档 `{delay, topic}`）；没写的项用 `default` 的值。代码里注册的消费者和配置一一对应，多一个少一个都启动失败。
3. `make migrate`：`queue topic create` 在库里建出新的 topic。
4. 发送：模块的 `Boot` 里用 `a.Queue.MustTopic("<topic>")` 取 topic，交给处理器或 service；发送用 `Publish(ctx, msgs...)`（一次可以多条）或 `PublishJSON(ctx, key, v)`，返回写到的分区和位置。
5. 消费：模块的 `Consumers` 返回 `[]mqueue.Consumer{{Name, Topics, Handler}}`。`Consumers` 在 `app.New` 创建队列时调用，这时还没有 `Boot`，只能取日志这类已经创建好的组件；处理函数执行时应用已经 `Boot`。
6. 重新启动 `make run` 和 `make consumer`。

### 处理函数的规则

- **要能重复执行**：投递是至少一次，进程在提交位置前退出时，重启后同一条消息会再处理一次；`Publish` 返回错误时消息可能已经写入，重发会产生重复。按业务 ID 判断是否处理过。
- **同一个 key 按顺序处理**：同一个 key 的消息写到同一个分区，一个分区里的消息串行处理。key 为空时轮流写到各个分区。
- **失败的去处**：返回错误时原地重试 `attempts` 次（间隔 `backoff` 翻倍），再按 `retry` 的档位转到重试 topic、过了 `delay` 再处理，最后进死信 topic；返回 `mqueue.Permanent(err)` 时跳过所有重试，直接进死信。panic 当作一次失败。
- **超时**：处理函数的 ctx 带 `handle_timeout` 的截止时间，调用外部服务、查库都要用这个 ctx。
- **日志**：处理函数的 ctx 里带着 `consumer`、`topic`、`partition`、`position`、`attempt`，用 `InfoContext(ctx, ...)` 这类带 ctx 的方法记日志时自动带上。队列自己的日志在 `queue` 通道。
- 消费者名就是消费组 ID，上线后不要改名，改名相当于换成一个新的消费组，会按 `start` 重新开始读。

### 死信

进死信的消息不删除，按死信 topic 的 `retention` 过期。每个消费者在死信 topic 上有一个游标，之前的处理过，之后的还没处理：

```bash
go run ./cmd/app queue dead-letter list                                              # 各消费者还没处理的死信条数
go run ./cmd/app queue dead-letter show webhook_process --limit 20                   # 还没处理的前 20 条，带错误信息
go run ./cmd/app queue dead-letter replay webhook_process --limit 1                  # 改好代码后先重新处理一条看看
go run ./cmd/app queue dead-letter replay webhook_process --all
go run ./cmd/app queue dead-letter skip webhook_process --partition 2 --limit 1     # 跳过，不处理
```

重新处理把死信写到消费者的第一个重试 topic，由运行中的消费者处理，所以要重新处理的消费者在 `retry` 里至少配一档。

### 部署

- 发布顺序：`migrate up` → `queue topic create` → `serve` 和 `queue consumer run`。前两步只从一个地方执行，不要写进每个进程的启动命令。
- `serve` 不运行消费者，`queue consumer run` 是单独的常驻进程（单独的容器或 systemd 服务），两个进程都要在同一台机器上，库文件所在的 `runtime/` 挂同一个 volume，不要放在 NFS 等网络文件系统上。
- 停止 `queue consumer run` 时发 SIGTERM，它会处理完手上的消息、提交后再退出，最多等 `handle_timeout`；容器编排里的停止等待时间要比它长。
- 进程直接挂掉时，它持有的分区要等 `session_timeout` 过后才会被重新运行的实例接手。

## 约定

- 处理器写成 `func(w http.ResponseWriter, r *http.Request) error`，用 `mhttpx.Handle` 包装后注册路由，成功时用 `mhttpx.WriteJSON` 写响应。处理器要用到 Boot 里创建的东西（如 topic）时，写成返回处理器的函数，如 webhook 的 `handleReceive(topic)`。
- 文章模块的处理器按动作命名，如 `get`、`list`、`create`、`update`、`delete`。HTTP 和 CLI 共用 service 的输入输出与校验规则。
- 错误用 `mhttpx` 的错误类型直接 `return`，响应是 RFC 9457 的 problem JSON：
  - `mhttpx.BadRequest`、`mhttpx.NotFound`、`mhttpx.Conflict` 等返回对应状态码，说明用 `mlang.T` 翻译；
  - 文章模块用 `mhttpx.ReadJSON` 解析请求体，在 service 里用 `mvalid.Validate` 校验，校验失败响应 422；webhook 模块原样发送请求体，由消费者判断是否为有效 JSON；
  - 其他错误原样返回，响应 500，错误详情只写日志，不返回给客户端。
- 处理器依赖的外部对象用接口表示，接口定义在使用方，如 webhook 的 `publisher`（`*mqueue.Topic` 实现了它），测试里换成假的。
- 多个模块共用的项目级代码（如第三方服务的客户端）放在 `internal/infra/<用途>/`，子包按用途命名，如 `internal/infra/sms`；不要建 common、util、platform 这类看名字不知道放什么的包。drugox 已经提供的直接用，不要再包一层，如发送消息直接用 `a.Queue.MustTopic(...)`。没有共用代码时不建 `internal/infra`。
- 界面文本（响应里给人看的文字）用 `mlang.T` 翻译；同一原文需要按语境区分译文时用 `mlang.TC`，按数量区分单复数时用 `mlang.FormatPlural`。英文原文（含单数和复数形式）和 `mlang.TC` 的语境参数必须是字符串字面量。占位符写成 `{{.Name}}`，数据用 `map[string]any{"Name": name}` 传入。
- 日志用 `a.Log.Channel("<模块名>")` 取 logger，记录时用 `InfoContext(ctx, ...)` 这类带 ctx 的方法，日志会自动带上 request_id，在消费者里会带上消息的位置。
- 代码注释用中文；导出的标识符都要有以名字开头的注释；错误信息字符串用英文、小写开头、不带句号。
- 测试表驱动，断言用 testify；处理器用 `httptest` 测，处理函数直接调用，参考 `internal/module/article/entry/http_test.go`、`internal/module/webhook/` 的测试和 `cmd/app/main_test.go`。数据库和队列测试使用临时库，不要读写开发数据。
- 提交前 `make check`。

## 表结构

迁移用 drugox 的 [mmigrate](https://pkg.go.dev/github.com/qq1060656096/drugox/mmigrate) 管理，只能往前：

- 迁移文件放在 `migrations/<分组>/`，分组是 `database` 配置里的分组，本项目用 `default` 存业务数据、`queue` 存队列数据。文件名是 `<序号>_<日期>_<名字>.<模块>.<驱动>.sql`，每个分组一条序号线。
- `migrations/queue/000001_*` 建消息队列的表，内容是 drugox 的 `mqueue/database` 包 `Schema("sqlite")` 返回的 SQL。已经执行过的迁移不要改；drugox 升级后队列的表结构有变化时，按它的说明新增一个迁移。
- 业务迁移用 `drugox migrate new <模块> <名字> --driver sqlite`，队列迁移另加 `--group queue`。用 `make migrate` 执行两个分组的迁移并创建 topic。执行过的迁移记在库里的 `mmigrate_history` 表，不会再执行。

## 更新翻译

1. 代码里写英文原文：`mlang.T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": name})`。
2. 执行 `make lang`：扫描源码（跳过测试文件），模块里的文本写进 `internal/module/<模块>/translations/<语言>.toml`，模块外的写进 `translations/<语言>.toml`；已有的翻译保留，新文本写空值占位。目标语言是配置 `lang.languages` 里除源语言外的语言。
3. 在 TOML 文件里填上译文，空值视为没翻译，显示原文：

   ```toml
   ["Hello, {{.Name}}!"]
   other = "你好，{{.Name}}！"
   ```

`make lang` 会重写整个翻译文件，文件里的注释不会保留。改了原文就是一条新消息，要重新翻译。

请求的语言按这个顺序协商，都没有时用 `lang.default_language`：查询参数 `?lang=zh-CN` → cookie `lang` → 请求头 `X-Language` → `Accept-Language`。

## drugox 文档

各包的完整文档：<https://pkg.go.dev/github.com/qq1060656096/drugox>

- [app](https://pkg.go.dev/github.com/qq1060656096/drugox/app)：应用内核、模块、生命周期、配置段、命令行
- [mqueue](https://pkg.go.dev/github.com/qq1060656096/drugox/mqueue)：消息队列：topic、消费者、配置、投递保证、失败处理、死信、database 驱动
- [mhttpx](https://pkg.go.dev/github.com/qq1060656096/drugox/mhttpx)：处理器写法、RFC 9457 错误、请求体解析、中间件、鉴权接口
- [mvalid](https://pkg.go.dev/github.com/qq1060656096/drugox/mvalid)：按 validate 标签校验、校验提示语的翻译
- [mlang](https://pkg.go.dev/github.com/qq1060656096/drugox/mlang)：翻译、带语境的翻译、复数、语言协商
- [mmigrate](https://pkg.go.dev/github.com/qq1060656096/drugox/mmigrate)：迁移文件的规则、执行和状态
- [mconfig](https://pkg.go.dev/github.com/qq1060656096/drugox/mconfig)：配置文件、`.env` 和 `${VAR}` 展开
- [mlog](https://pkg.go.dev/github.com/qq1060656096/drugox/mlog)：日志通道和输出
- [mjob](https://pkg.go.dev/github.com/qq1060656096/drugox/mjob)：模块的任务、任务日志、不做调度和加锁
