# drugox-saas 开发规范

本项目由 [drugox](https://github.com/qq1060656096/drugox) 的 saas profile 生成：多租户，每个租户一个 MySQL 库，加上 Redis、缓存和消息队列。请求按请求头 `x-tenant-id` 识别租户，示例模块 `article`（增删改查）的数据存在当前租户的库里，缓存按租户隔离；所有租户共用的数据（如队列的表）放在平台库里。队列有两个连接：`events`（Kafka）和 `main`（消息存在平台库里），各有一个示例模块：`webhook` 用 `events`，`mail` 用 `main`，消息自动带着发送时的租户。应用内核、中间件、错误格式、翻译、消息队列、租户识别等都由 drugox 提供，项目里只写业务模块。新模块照 `internal/module/article` 写，要用队列时再参考 `webhook`、`mail`。多租户怎么工作见「多租户」。

## 常用命令

```bash
cp .env.example .env    # 第一次运行前：本地环境变量（.env 不提交）
docker compose up       # 启动 MySQL（平台库和示例租户库 tenant_1、tenant_2）、Redis、Kafka、应用和消费者：先执行数据库迁移、建 topic 和消费组，应用热重载运行，默认监听 :8080
make up                 # 同上，后台启动，等到都健康后返回；make down 停止，make logs 看日志
make migrate            # 执行还没执行的迁移（平台库和每个租户库），再建配置里还没有的 topic 和消费组（compose 的 migrate 服务）；make migrate-status 看迁移状态
make consumer           # 在宿主机运行消费者（不热重载）；make run 在宿主机热重载运行 HTTP 服务
make test               # 单元测试
make test-integration   # 集成测试：先启动 compose 里的 MySQL 和 Redis，Kafka 用测试进程里的 kfake
make check              # 提交前检查：格式 + vet + lint + 单元测试
make lang               # 从源码提取待翻译文本，更新翻译文件
make build              # 编译到 bin/
make docker-build       # 构建生产镜像
make help               # 列出所有 make 目标
```

应用自带的命令行（`go run ./cmd/app <命令>`，编译后是 `bin/drugox-saas <命令>`；容器里是 `docker compose exec app go run ./cmd/app <命令>`）：

```bash
serve                       # 启动 HTTP 服务，收到 SIGINT、SIGTERM 后优雅关闭；不运行消费者
config check                # 加载并校验配置，打印生效的配置（敏感值打码）
module list                 # 按注册顺序列出模块、它们依赖的模块和加的命令
route list                  # 启动应用（不启动 HTTP），按路径列出所有路由和注册它们的模块
job list                    # 按模块注册顺序列出所有模块的任务（app.Module 的 Jobs），名字是 <模块名>:<任务名>
job run <名字>              # 先用 job list 查看已注册的任务，再按名字执行一次（不启动 HTTP）；给 crontab、K8s CronJob 调用，失败时退出码非零
migrate up                  # 执行还没执行的迁移（平台库和每个租户库）；--group business --database tenant_3 只执行一个库；migrate status 看状态
queue topic list            # 列出配置里的 topic 和它们在后端里的状态：不存在、分区数或保留时间和配置不一致时标出来
queue topic create --all    # 建出还没有的 topic，已有的不动；只建一部分时把 --all 换成 topic 名，加 --dry-run 什么都不改，只打印数据库连接上要执行的 SQL
queue consumer list         # 列出配置里的消费组：订阅的 topic、次数用完后怎么办、死信 topic 和死信消费组
queue consumer create --all # 给还没有位置的消费组（连同死信消费组）定下起始位置，已有的不动；只建一部分时把 --all 换成 group_id，--dry-run 同上
queue consumer lag          # 各消费组在每个分区上的积压
queue consumer run --all    # 运行所有消费组，只运行一部分时把 --all 换成 group_id；收到 SIGINT、SIGTERM 后处理完手上的消息再退出
queue dead-letter list      # 各消费组还没处理的死信条数
queue dead-letter show      # 查看死信，如 queue dead-letter show mail.deliver --limit 20
queue dead-letter replay    # 重新处理死信：直接调用处理函数，如 queue dead-letter replay mail.deliver --limit 1
queue dead-letter skip      # 跳过死信，只移动游标
lang extract                # 提取待翻译文本（make lang 调用的就是它）
version                     # 打印应用、drugox 和 Go 的版本
```

`queue` 的子命令都可以加 `--connection <连接名>`，只看一个连接。

模块也可以加自己的命令（`app.Module` 的 `Commands`），示例模块的写在 `internal/module/article/entry/cmd.go`：

```bash
article get 1 --tenant 1                    # 按 ID 打印租户 1 的一篇文章（JSON）
article create --tenant 1 --title Hello     # 在租户 1 新建文章并打印；校验规则和 HTTP 接口相同，提示语按 lang.default_language 翻译
```

命令行不经过租户中间件，`--tenant` 必填，放进 ctx 后和 HTTP 请求一样在这个租户的库上执行。

全局参数 `--config`（默认 `config/config.yaml`）、`--env-file`（默认 `.env`，不存在时忽略）。配置文件、`.env`、`translations/`、`runtime/` 都相对当前目录，命令要在项目根目录执行。

自带命令的帮助、提示和报错有中英文两种，按环境变量 `DRUGOX_LANG`（`en`、`zh-CN`）、`drugox lang set` 保存的默认语言、系统语言的顺序决定，都没有时是英语；表格和模块的命令不受影响，脚本、CI 里要固定用英语时设 `DRUGOX_LANG=en`。

## 目录结构

```
cmd/app/main.go                     入口：options() 里注册所有模块（Modules）和迁移（Migrations），app.Main 执行命令行
cmd/app/main_test.go                单元测试：version 命令；按配置创建队列，配置里的消费组和模块注册的对得上（TestQueueConfig）
cmd/app/main_integration_test.go    集成测试：用真实配置（租户库换成测试库）、测试库和 kfake 启动应用，检查租户识别和隔离，走一遍增删改查，
                                    再运行消费组处理完两个示例的消息
config/config.yaml                  配置（提交），敏感值写成 ${VAR}，值放在 .env
.env.example                        环境变量示例（提交），复制成 .env 使用（不提交）
.drugox.yaml                        drugox new 写入：记录生成项目用的 profile，drugox module new 按它选样板（提交）
docker-compose.yml                  开发环境：mysql、redis、kafka、migrate（执行数据库迁移、建 topic 和消费组）、app（热重载）、consumer（消费者）
docker/mysql/01-tenants.sql         mysql 容器第一次启动时执行：建示例租户库 tenant_1、tenant_2
migrations/embed.go                 把迁移文件嵌入程序（migrations.FS），见「表结构」
migrations/embed_test.go            单元测试：迁移文件符合 mmigrate 的规则（mmigrate.Check），不用连数据库
migrations/default/                 default 分组（平台库）的迁移文件 <序号>_<日期>_<名字>.<模块>.<驱动>.sql；000001 建消息队列的表
migrations/business/                business 分组（租户库）的迁移文件，在每个租户库上各执行一遍；000001 建 article 的表
internal/infra/tenantdb/            租户 ID 到租户库的映射和切库（tenantdb.DB 的 Use），各模块共用，样板 article 导入它，不能删
internal/infra/<用途>/              可选：多个模块共用的其他项目级基础设施，见「约定」
internal/module/<模块>/             业务模块，一个模块一个目录
internal/module/article/            示例模块：文章的增删改查，模块内参考 Kratos 分成 entry、service、biz、data 四层
  module.go                         Module()：模块名、嵌入的翻译；Boot 里按 data → biz → service 组装，Routes、Commands 里注册入口
  translations/zh-CN.toml           本模块的中文翻译，子包里的文本也写在这里
  entry/doc.go                      入口层的说明：每种调用方一个文件
  entry/http.go                     HTTP 接口：路由、路径和查询参数、JSON，service 的错误转成 HTTP 状态码
  entry/cmd.go                      命令行子命令：article get、article create
  entry/http_test.go                HTTP 接口单元测试：内存 ArticleRepo + httptest
  entry/cmd_test.go                 命令行单元测试：内存 ArticleRepo
  service/article.go                应用层：各入口共用的输入输出类型和校验规则（validate 标签），调用 ArticleUsecase
  service/article_test.go           应用层单元测试：内存 ArticleRepo，直接调用方法
  service/imports_test.go           检查 service 不引用 net/http、chi、mhttpx、cobra
  biz/article.go                    业务层：Article 领域对象、状态常量、ErrNotFound、ArticleRepo 接口、ArticleUsecase
  biz/article_test.go               usecase 单元测试：记录调用的假 ArticleRepo
  biz/biztest/repo.go               ArticleRepo 的内存实现（不分租户，记下 ctx 里的租户），service、entry 的单元测试共用
  data/article.go                   数据层：ArticleRepo 的实现，在租户库上用 gorm 存取 + 单篇文章的读缓存（按租户隔离）
  data/article_test.go              单元测试：表名和本模块的迁移（migrations/business/ 里文件名的模块是 article）建的表一致
  data/article_integration_test.go  集成测试：两个临时租户库 + 执行项目的迁移 + memory 缓存，检查租户之间互不可见
internal/module/webhook/            Kafka 队列的示例：POST /webhooks/{source} 用生产者 webhook 发送到 events 连接上的 topic webhook.received，
                                    消费组 webhook.process 处理
  module.go                         Module()：Boot 里取生产者组装各层，Routes 注册接口，Consumers 注册消费组的处理函数
  entry/http.go、entry/queue.go     HTTP 接口；消费组的处理函数，内容不是 JSON 时返回 mqueue.Permanent，不重试，直接进死信
  service/、biz/                    应用层、业务层，同 article；biz.EventQueue 是发送事件的接口
  data/webhook.go                   biz.EventQueue 的实现：用 mqueue 的生产者发送，key 是来源，内容是原样的请求体
  wiring_test.go                    用 SQLite 上的数据库队列启动只有本模块的应用，从接口收到请求到处理完、进死信走一遍
internal/module/mail/               数据库队列的示例：POST /mails 用生产者 mail 发送到 main 连接上的 topic mail.send，消费组 mail.deliver 发送
  entry/http.go、entry/queue.go     HTTP 接口（演示用，没有鉴权）；消费组的处理函数，解不出来、通不过校验的消息直接进死信
  service/、biz/                    应用层、业务层；biz.MailQueue 是待发送的队列，biz.Mailer 发送邮件
  data/mail.go                      biz.MailQueue 的实现（编码成 JSON 后发送，key 是收件人）；biz.Mailer 的示例实现（只记日志）
  module_test.go                    检查 data 写进队列的消息 entry 能原样读回来
  wiring_test.go                    同 webhook，从接口提交邮件到发送完走一遍
translations/                       可选：项目级翻译，放模块外的文本，可以覆盖 drugox 和模块的翻译
runtime/logs/app.log                可选文件日志（默认关闭，不提交）
```

内置的 HTTP 地址：`/healthz`（进程活着就返回 200）、`/readyz`（检查 MySQL 和 Redis，失败返回 503；不检查 Kafka），不要对公网开放。这两个地址不经过租户中间件，不用带 `x-tenant-id`。

## 新增模块

以 `article` 为样板：

1. 生成模块：`drugox module new <名字>`（按 `.drugox.yaml` 记录的 saas profile，复制 `internal/module/article` 并改名，再把 article 的建表迁移改名后复制到 `migrations/business/`，序号接在这个分组最后一个迁移后面），或者照 `internal/module/article` 手写。名字只用小写字母、数字、下划线，例如 `order_item`。生成的模块和 article 一样把数据存在租户库里；要存进平台库时改成用 `a.DB.MustDefault()`，迁移移到 `migrations/default/`。
2. 在 `cmd/app/main.go` 的 `options()` 里，`Modules` 加上 `<名字>.Module()`，模块按注册顺序启动。模块用到别的模块时，在 `Requires` 里写上被依赖的模块名，并把被依赖的模块注册在前面，否则启动时报错。
3. 改 `biz` 里的领域对象、`data` 里的 `record`（表的一行）和 `migrations/business/` 里新模块的建表迁移（文件名里的模块是新模块名；还没执行过，可以直接改），然后 `make migrate`（或重启 `docker compose up`）在每个租户库里建表。
4. 按需改 `biz`（业务规则）、`data`（存取和缓存）、`service`（输入输出类型和校验规则）、`entry`（路由和命令；用不到的入口文件可以删掉，同时删掉 `module.go` 里对应的 `Routes` 或 `Commands`）。
5. 模块需要配置时，在 `config/config.yaml` 加一个和模块同名的顶层段，在 `Boot` 里用 `a.Config.Decode("<名字>", &cfg)` 解码。顶层段只能是 drugox 的核心段和已注册的模块名，拼错会启动失败。
6. 要用队列时照 `internal/module/webhook`（Kafka）或 `internal/module/mail`（数据库）加上发送和消费组，见「消息队列」。
7. 写测试，`make check`、`make test-integration` 通过后再提交。

样板 article 不用队列是有意的：消费组要和配置一一对应，样板里注册了消费组的话，生成的新模块在配置里没有对应的消费组，应用会启动失败。

`app.Module` 的字段：`Name`（模块名，也是配置段名和建议的日志通道名）、`Requires`（依赖的模块名，必须注册在本模块前面）、`Translations`（嵌入的翻译目录，先 `fs.Sub` 到 `translations`）、`Boot`（启动时组装服务）、`Routes`（注册路由，拿到的是本模块独立的路由分组）、`Shutdown`（关闭时释放资源）、`Commands`（模块自己的子命令）、`Jobs`（模块的任务：跑完就结束，由系统定时任务调用 `job run <模块名>:<任务名>` 执行；任务名不带模块名，在本模块里不重复即可；同一个任务不能同时执行几份时在 `Run` 里自己加锁）、`Consumers`（给配置里的消费组注册处理函数，由 `queue consumer run` 运行，见「消息队列」）。

### 分层

模块内参考 Kratos 分成四个子包，依赖方向是 entry → service → biz ← data，只有模块根目录的 `module.go` 同时认识各层：

```
entry（HTTP、命令行等入口） → service（应用层：输入输出、校验） → biz（领域对象、业务规则） ← data（存取、缓存）
```

- `entry`：入口层，每种调用方一个文件：`http.go`（HTTP 接口）、`cmd.go`（命令行子命令）、`queue.go`（消费组的处理函数，见 webhook、mail），要加任务（`Jobs`）时写在 `job.go`，以后加 gRPC 时照样加 `grpc.go`。只做格式转换：解析路径参数、查询参数、命令行参数，HTTP 请求体用 `mhttpx.ReadJSON` 只解码；调用 service；把 service 的错误转成调用方能理解的形式（`biz.ErrNotFound` 在 HTTP 里是 404，在命令行里是翻译后的提示；`tenantdb.ErrUnknownTenant` 在 HTTP 里是 400），把结果写成响应或打印出来。只调用 service，不直接调用 biz。
- `service`：应用层，各入口共用。输入输出类型（`CreateInput`、`ListQuery`、`Output`……）和校验规则（`validate` 标签）都在这里；方法先用 `mvalid.Validate` 校验，再转成 `biz.Article` 调用 `ArticleUsecase`，结果转成输出类型。不写业务规则；不引用 `net/http`、chi、mhttpx、cobra（`service/imports_test.go` 检查），不知道是谁在调用。返回的错误有四类：`*mvalid.Error`（校验失败）、`biz.ErrNotFound`、data 层原样传上来的 `tenantdb.ErrUnknownTenant`（租户没有租户库）、其他错误。
- `biz`：领域对象（`Article`）、业务规则（`ArticleUsecase`，如新建文章默认是草稿）和它需要的存取接口 `ArticleRepo`（接口定义在使用方）。不引用 mhttpx、gorm、cache，不认识输入输出类型和表结构；找不到时返回包内的 `ErrNotFound`。
- `data`：实现 biz 里的接口，管数据库、缓存和发送消息（如 webhook 的 `biz.EventQueue`）。表的一行和缓存里的 JSON 用本包的 `record`，和 `biz.Article` 互相转换，表结构、缓存格式和领域对象可以各自变化。找不到时返回 `biz.ErrNotFound`，其他错误用 `%w` 包装后返回，gorm 的错误不漏到上层。租户数据的读写都在 `TenantDB.Use` 的回调里做，见「多租户」。
- `Boot` 里组装：`data.NewArticleRepo(tenantdb.New(a.DB), a.Cache.MustBin("tenant"))` → `biz.NewArticleUsecase(repo)` → `service.NewArticleService(uc)`；`Routes` 里调用 `entry.NewHTTP(svc).Routes(r)`，`Commands` 里返回 `entry.Command(func() *service.ArticleService { return svc })`：构造命令时还没有 Boot，所以传取 svc 的函数，执行命令时再取。`Must*` 只在 Boot 这类启动装配阶段用。
- 跨层用到的类型和构造函数要导出，并写以名字开头的注释；只在本层用的（如处理器方法、`record`）不导出。
- `ArticleService` 在 Boot 里才创建，service 和 entry 的测试直接用 `biztest.NewRepo` 构造 usecase 和 service，不要靠 `Module().Routes(r, nil)`，见 `entry/http_test.go`。
- 模块很小也保持四个子包，所有模块结构一致；一个模块里有多个实体（如订单和订单项）时，每层按实体分文件（如 `biz/order.go`、`biz/order_item.go`），entry 按调用方分文件。

## 数据库

- 两个分组：`database.default.default` 是平台库，DSN 写在 `.env` 的 `DB_DEFAULT_DSN`（带库名，`parseTime=true`），放所有租户共用的数据，队列的 `main` 连接也存在这里（表名以 `mqueue_` 开头）；`database.business` 是租户库，见「多租户」。
- 租户数据用 `tenantdb.New(a.DB)` 交给 data 层，在 `Use` 的回调里读写，回调里的 `tx` 已经带着 ctx。平台库的数据在 `Boot` 里用 `a.DB.MustDefault()`（即 `a.DB.MustConn("default", "default")`）取一次 `*gorm.DB`，交给 data 层复用；每次查询都要 `db.WithContext(ctx)`，请求取消或超时时查询才会停下。
- gorm 找不到记录返回 `gorm.ErrRecordNotFound`，data 层里转成 `biz.ErrNotFound`，不要让 gorm 的错误漏到 biz、service。
- 表约定：InnoDB、utf8mb4；主键 `BIGINT UNSIGNED AUTO_INCREMENT`；时间用 `DATETIME(3)`，写入前截断到毫秒（见 `data/article.go` 的 `now`），写入后返回的时间和之后读出来的一致；常用的查询条件加索引。
- 只更新部分列时用 `Updates(map[string]any{...})`。MySQL 默认只统计值真正变了的行，`RowsAffected == 0` 不一定是不存在；`data/article.go` 的 `Update` 更新后读回整行，用它判断是否存在。

### 表结构

表结构用 drugox 的数据库迁移管理（[mmigrate](https://pkg.go.dev/github.com/qq1060656096/drugox/mmigrate)），只能往前：

- 项目的迁移文件都放在根目录的 `migrations/<分组>/`，分组是 `database` 配置里的分组：`default/` 在平台库上执行，`business/` 在每个租户库上各执行一遍。每个分组一条序号线，各模块的迁移按建的先后排在同一条线上，跨模块的改动也按序号执行。
- 文件名是 `<序号>_<日期>_<名字>.<模块>.<驱动>.sql`，如 `000002_20261215_add_articles_slug.article._.sql`：序号从 `000001` 连续编号，日期是建文件那天的 UTC 日期，名字说明这个迁移做什么，模块是这个迁移属于哪个模块（只是标签，写进记录表和日志），驱动写 `_` 表示所有数据库通用。分组目录里只放迁移文件。
- 新建迁移用 `drugox migrate new <模块> <名字> --group business`（租户库）或不加 `--group`（平台库）：生成下一个序号、当天日期的空文件，在里面写 SQL。
- 迁移文件嵌入程序：`migrations/embed.go` 里 `//go:embed */*.sql`，`cmd/app/main.go` 的 `options()` 把 `migrations.FS` 交给 `app.Options` 的 `Migrations`。`migrations/embed_test.go` 用 `mmigrate.Check` 检查文件名、序号和语句，`make test` 时就能发现问题。
- 一个文件可以写多条语句，每条以 `;` 结尾；存储过程、触发器这类语句里本身带 `;` 的，前后加一行 `-- +mmigrate StatementBegin`、`-- +mmigrate StatementEnd`。
- 执行：`docker compose up` 时 migrate 服务先执行 `go run ./cmd/app migrate up`，再启动应用；compose 已经在运行时用 `make migrate`。`make migrate-status` 列出每个库（平台库和每个租户库）执行到的序号和待执行的迁移。应用在宿主机运行时直接 `go run ./cmd/app migrate up`。租户多时一个租户库出错就停，修好后重新执行，已经执行过的库会跳过已执行的迁移。
- 执行过的迁移记在每个库的表 `mmigrate_history` 里，不会再执行。同一个库里按序号执行：被依赖的模块的表先建，它的迁移序号就小。
- 出错就停，错误里有库、序号、文件名和第几条语句；修好后重新执行，从失败的那个迁移接着执行。MySQL 的 DDL 不能回滚，同一个文件里前面已经执行的语句不会撤销，所以一个迁移只做一件事，执行前先确认语句。
- 改表结构：用 `drugox migrate new` 新增一个迁移（序号是这个分组里最大的序号加 1），写 `ALTER TABLE`。已经执行过（尤其已经上线）的迁移不改、不删、不重新编号；没有回退，要撤销改动就再新增一个迁移。还没执行过、也没提交的迁移可以直接改。
- 两个分支各加了同一个序号的迁移时，合并后执行报 `duplicate version`：把后合并的那个改成下一个序号，日期不用改。
- 部署：镜像里的程序带着迁移，发布前用新镜像执行一次 `migrate up`，成功后再更新应用，见 README 的「构建」。`migrate up` 不加锁，只从一个地方执行，不要写进每个副本的启动命令。

## 缓存

- `cache` 段配了三个 bin：`tenant`（redis，按租户隔离，存租户数据）、`default`（redis，所有租户共用）和 `local`（memory，每个进程一份，重启清空）；redis 的两个默认过期 1 小时。在 `Boot` 里用 `a.Cache.MustBin("tenant")` 取，交给 data 层复用：缓存属于数据层，biz 不知道有缓存。
- key 自动加上前缀 `<prefix>:<bin>:`，`tenant` bin 还加上 `t:<租户 ID>:`；`prefix` 默认是应用名，可以用环境变量 `CACHE_PREFIX` 覆盖，多个应用或环境共用一个 Redis 时前缀要不同。模块里的 key 以模块名开头，如 `article:42`，不用自己拼租户 ID。
- 读：`mcache.Remember(ctx, c, key, ttl, fn)` 先读缓存，没有就调用 fn 并写入，fn 出错时不缓存（找不到的文章不会被缓存）；也可以用 `mcache.GetJSON`、`mcache.SetJSON`，没有时返回 `mcache.ErrMiss`。ttl 为 0 用 bin 的默认过期时间。
- 写：修改、删除数据之后 `c.Delete(ctx, key)` 删除缓存，见 `data/article.go` 的 `Update`、`Delete`。
- `Remember` 在进程内合并同一个 key 的并发调用（防击穿），多个实例各自最多执行一次。合并时 fn 收到的 ctx 不随请求取消（租户 ID 还在），fn 里查库要自己设超时，见 `data/article.go` 的 `findTimeout`。

## 消息队列

队列的概念、配置名和处理模型都和 Kafka 一致：业务代码用生产者往 topic 发送消息，消费组在单独的 `queue consumer run` 进程里一条条处理。业务代码只写发什么、怎么处理，换后端只改配置。完整说明见 [mqueue](https://pkg.go.dev/github.com/qq1060656096/drugox/mqueue)。

`config/config.yaml` 的 `queue` 段是连接的列表，一个连接是一个后端，按用途起名。本项目配了两个：

| 连接 | 后端 | 适合 | 示例 |
| --- | --- | --- | --- |
| `events` | Kafka（`driver: kafka`），broker 地址在 `.env` 的 `KAFKA_BOOTSTRAP_SERVERS` | 量大、要多台机器一起消费、要接 Kafka 生态的工具 | `webhook`：外部系统推过来的 webhook |
| `main` | 数据库（`driver: database`），消息存在平台库的 `mqueue_` 表里（所有租户共用一套 topic） | 量不大、不想为它依赖 Kafka 的后台任务；可以用 SQL 直接查 | `mail`：异步发邮件 |

每个连接下面是它自己的 `topics`（程序读写的所有 topic，死信 topic 也在内）、`producers`（生产者：一组发送参数，Kafka 上还有 `acks`、`enable_idempotence`、`compression_type`）和 `consumers`（消费组）。每一项都必填，没有默认值；写错、多写、少写都启动失败，错误一次报全，每条指出是哪一项。启动时不连后端。

代码里总是先取连接：`a.Queue.MustConnection("<连接>")`，再在连接上取生产者、注册消费组。换后端不用改代码，只改连接的 `connection` 块（换成数据库时去掉生产者的三项 Kafka 参数）；但已经在旧后端里的消息、消费组的位置和死信不会跟过去，先让旧后端里的积压处理完、死信处理掉再换。

### 加一个 topic 和消费组

1. 在连接的 `topics` 里声明 topic：`name`（就是后端里的名字，只用字母、数字、`.`、`_`、`-`，如 `order.created`）、`partitions`（分区数）、`retention`（保留时间，0 表示永久保留）。也可以执行 `queue topic create <名字> --connection <连接> --partitions <分区数> --retention <保留时间> --save-config`：在本地建出 topic，同时把它加到 `config/config.yaml` 里这个连接的 `topics` 末尾，文件里别的内容不动。
2. 发送：连接的 `producers` 里有合适的生产者就复用，没有就加一个。在 data 层实现 biz 里定义的发送接口，用生产者的 `Send(ctx, topic, msgs...)`：同步发送，一次可以发多条，返回每条的分区和 offset；topic 没在这个连接上声明时返回错误，一条都不发。模块的 `Boot` 里用 `a.Queue.MustConnection("<连接>").MustProducer("<生产者>")` 取生产者，连同 topic 名交给 data 层。消息（`mqueue.Message`：`Key`、`Value`、`Headers`）的格式由 data 层决定，见 `webhook/data`、`mail/data`。
3. 消费：在连接的 `consumers` 里加消费组，各项的含义见 `config/config.yaml` 里的注释；`on_exhausted: dead_letter` 时还要 `dead_letter_topic`（也要在 `topics` 里声明）和 `dead_letter_group_id`。在 `entry/queue.go` 里写处理函数 `func(ctx context.Context, msg mqueue.TopicMessage) error`：把消息解码成 service 的输入，调用 service，把错误转成队列能理解的形式，重试也不会成功的（解不出来、通不过校验、业务上不合法）返回 `mqueue.Permanent(err)`，其他错误原样返回。模块的 `Consumers` 里用 `a.Queue.MustConnection("<连接>").MustConsumer("<group_id>", handler)` 注册：它在 `app.New` 创建队列时调用，这时还没有 `Boot`，所以交给 entry 的是取 service 的函数，见 `webhook/module.go`。配置里的消费组和代码里注册的一一对应，多一个少一个都启动失败，`cmd/app/main_test.go` 的 `TestQueueConfig` 在单元测试里就能发现。
4. `make migrate`：`queue topic create --all` 建出新的 topic，`queue consumer create --all` 给新的消费组定下起始位置。
5. 发送和消费两边按同一个格式读写消息，改格式时两边一起改；写一个像 `mail/module_test.go` 这样的测试，检查 data 写的消息 entry 能读回来。

### 处理函数的规则

- **要能重复执行**：投递是至少一次，处理完才提交位置，进程在提交前退出时，重启后同一条消息会再处理一次。`Send` 超时或出错时不知道写没写进去（一次发多条时可能已经写进去一部分），队列不自动重发，业务重发就会有重复。按业务 ID 判断是否处理过；没有业务 ID 时用消息的 `Topic`、`Partition`、`Offset` 拼一个（重复投递、从死信重新处理时都不变），见 `mail/entry/queue.go`。
- **同一个 key 按顺序处理**：同一个 key 的消息写到同一个分区（和 Kafka 一样按 murmur2 定分区），一个分区里的消息一次处理一条，不同的分区同时处理。key 为空时由后端分散到各个分区。
- **失败的去处**：返回错误、超过 `handle_timeout`、panic 都算一次失败，原地重试：一条消息一共处理 `attempts` 次，间隔从 `backoff` 起每次翻倍（最长 1 小时），重试期间这个分区停在这条上。返回 `mqueue.Permanent(err)` 时不再重试。次数用完后按 `on_exhausted`：`dead_letter` 写进死信 topic（写不进就一直重试，分区停着），`drop` 记一条 error 日志后丢掉。没有重试 topic、延迟消息。
- **超时**：处理函数的 ctx 带 `handle_timeout` 的截止时间，调用外部服务、查库都要用这个 ctx。
- **租户**：消息带着发送时的租户，处理函数的 ctx 里有它，读写租户数据和 HTTP 请求里一样，见「多租户」。header 名 `x-tenant-id` 和以 `mqueue.` 开头的是队列自己用的，业务的 header 不能用。
- **日志**：处理函数的 ctx 里带着 `group_id`、`topic`、`partition`、`offset`、`attempt`，消息带着租户时还有 `x-tenant-id`，用 `InfoContext(ctx, ...)` 这类带 ctx 的方法记日志时自动带上。队列自己的日志在 `queue` 通道。
- `group_id` 上线后不要改：改名相当于换成一个新的消费组，按 `auto_offset_reset` 重新开始读。

### 死信

每个 `on_exhausted: dead_letter` 的消费组有自己专用的死信 topic 和死信消费组。死信上带着原消息的 topic、分区、offset、时间，处理的次数和最后一次的错误；死信消费组在死信 topic 上提交的位置就是游标，之前的处理过，之后的待处理。进死信的消息不删除，按死信 topic 的保留时间过期。命令都按 `group_id`：

```bash
go run ./cmd/app queue dead-letter list                                        # 各消费组还没处理的死信条数
go run ./cmd/app queue dead-letter show mail.deliver --limit 20                # 还没处理的前 20 条，带错误信息
go run ./cmd/app queue dead-letter replay mail.deliver --limit 1               # 改好代码后先重新处理一条看看
go run ./cmd/app queue dead-letter replay mail.deliver --all
go run ./cmd/app queue dead-letter skip webhook.process --partition 0 --limit 1   # 跳过，不处理
```

重新处理在命令自己的进程里直接调用处理函数，不往任何 topic 写，不用等消费者；处理函数还是失败时停在那一条上，命令失败退出，它和它后面的仍然待处理。跳过只移动游标。同一个消费组的死信同一时间只从一个地方重新处理或跳过。

Kafka 上没有成员的消费组的位置只保留 broker 的 `offsets.retention.minutes`（默认 7 天），要设得不短于死信 topic 的保留时间，否则游标被清掉，处理过的死信重新显示成待处理；compose 里的 Kafka 设成了 30 天。

### 部署

- 发布顺序：`migrate up` → `queue topic create --all` → `queue consumer create --all` → 启动 `serve` 和 `queue consumer run --all`。前三步可以重复执行（已有的不动），只从一个地方执行，不要写进每个进程的启动命令。
- topic 和消费组可以由应用的账号建，也可以由运维照 `queue topic list`、`queue consumer list` 的表建好、给好权限，能不能建由后端的权限决定。`queue topic list` 标出分区数、保留时间和配置不一致的 topic，只有 topic 不存在才算错。数据库连接上要交给 DBA 执行时加 `--dry-run`，只打印 SQL。Kafka 账号要的权限见 [mqueue/kafka](https://pkg.go.dev/github.com/qq1060656096/drugox/mqueue/kafka)。
- 生产环境的 Kafka 一般要认证：`events` 连接的 `security_protocol` 改成 `SASL_SSL`，再写上 `sasl_mechanism`、`sasl_username`、`sasl_password`（值放 `.env`），见 `config/config.yaml` 里的注释。
- `serve` 不运行消费者，`queue consumer run` 是单独的常驻进程（单独的容器或 systemd 服务），可以跑多个实例分摊分区：Kafka 上是消费组的成员，数据库上靠库里的成员表和分区锁。
- 停止 `queue consumer run` 时发 SIGTERM，它会处理完手上的消息、提交后再退出，最多等 `handle_timeout`；容器编排里的停止等待时间要比它长（compose 里是 40 秒）。
- 进程直接挂掉时，它持有的分区要等 `session_timeout` 过后才会被别的实例接手。
- 单条消息最大 1000 KiB。Kafka 上还受 broker 的 `message.max.bytes` 限制（默认约 1 MiB），所以 webhook 的请求体上限是 512 KiB；MySQL 上一条消息还受 `max_allowed_packet` 限制，`sql_mode` 要是严格模式（默认就是），否则队列报错。

## 多租户

每个租户一个 MySQL 库，同一个 MySQL 实例上的租户库共用一个连接池。请求进来时识别租户，放进 ctx；读写租户数据时按 ctx 里的租户切到它的库，缓存 key 里带上租户 ID，发消息时消息带上租户，处理时再放回 ctx。

**识别租户**：`config/config.yaml` 的 `tenant` 段从请求头 `x-tenant-id` 取租户 ID（`required: true`，没有、不合规时响应 400），只作用于模块的路由，`/healthz`、`/readyz` 不受影响。业务里用 `mtenant.IDFromContext(ctx)` 取。请求头是客户端可以随意填写的，不能当作访问授权：接入登录后，业务里还要检查当前用户能不能访问这个租户（比如在模块的 `Routes` 里 `r.Use` 一个检查的中间件）。也可以改成按子域名识别（`resolvers: [subdomain]`，见 [mtenant](https://pkg.go.dev/github.com/qq1060656096/drugox/mtenant)）。外部系统推送的 webhook 一般不能加自定义请求头：在 `resolvers` 里加上 `query`（`[header, query]`），让对方把租户写进回调地址，如 `/webhooks/github?x-tenant-id=1`，并校验 webhook 的签名。

**租户库**：配置 `database.business` 的每个连接是一个 MySQL 实例，`dsn` 不带库名（`.env` 的 `DB_CLUSTER1_DSN`），`db_names` 列出这个实例上的租户库，`max_open_conns` 是这个实例上所有租户库共用的上限。租户 ID 到库名的映射在 `internal/infra/tenantdb`：库名是 `tenant_<租户 ID>`，不做任何转换，租户 ID 只能是小写字母、数字、下划线，否则当作不存在的租户。以后改成查平台库里的租户表（比如租户分布在多个实例上）时只改这个包。

**读写租户数据**：data 层依赖 `TenantDB` 接口（`internal/infra/tenantdb` 的 `DB` 实现它），在 `Use` 的回调里读写，见 `internal/module/article/data/article.go`：

```go
err := r.db.Use(ctx, func(tx *gorm.DB) error {
	// tx 已经切到 ctx 里的租户的库
	return tx.Create(&rec).Error
})
```

- 回调里只用 `tx`，不要把 `tx` 带出回调，不要在回调里再调用 `Use`（每层多占一个连接，并发高时会互相等到超时；要访问两个库就先后调用两次），不要做慢操作：回调期间占着一个连接，读写缓存、调用外部服务都放在回调外面。往下传 ctx 时用 `tx.Statement.Context`，误嵌套的 `Use` 会立即返回 `mdb.ErrNestedUse`。ctx 要带截止时间（HTTP 请求有超时，`Remember` 的回调里自己设，见 `findTimeout`）。
- gorm 的 `Migrator()` 在回调的 `tx` 上不能用，表结构只用迁移改。
- ctx 里没有租户、租户没有登记租户库时 `Use` 返回包装 `tenantdb.ErrUnknownTenant` 的错误，data 层原样传上去，entry 在 HTTP 里转成 400（"Unknown tenant"），在命令行里转成提示，见 `entry/http.go`、`entry/cmd.go`。
- 完整规则见 [mdb](https://pkg.go.dev/github.com/qq1060656096/drugox/mdb) 包文档的 Use。

**平台库**：所有租户共用的数据（租户列表、套餐、队列的表）放在 default 分组的库里，用 `a.DB.MustDefault()` 取，迁移写在 `migrations/default/`。

**缓存**：存租户数据用 `tenant` bin（`scope: tenant`），key 里自动带上租户 ID，不同租户互不可见；ctx 里没有租户 ID 时读写返回 `mcache.ErrNoTenant`。所有租户共用的数据用 `default` bin。

**命令行和任务**：不经过租户中间件。命令用 `--tenant` 指定租户（见 `entry/cmd.go` 的 `tenantContext`）；任务（`Jobs`）要处理所有租户时自己遍历：`a.DB.Targets("business")` 列出所有租户库（库名去掉 `tenant_` 就是租户 ID），对每个租户用 `mtenant.WithID(ctx, 租户 ID)` 放进 ctx 再调用 service。

**队列**：发送时 ctx 里的租户 ID 随消息写进 `x-tenant-id` header，处理时 mqueue 把它放回处理函数的 ctx，日志也带上 `x-tenant-id`；死信里也有（`queue dead-letter show` 的 `x-tenant-id`），重新处理死信时同样放回 ctx。所以处理函数里调用 service 读写租户数据和 HTTP 请求里一样。处理函数遇到 `tenantdb.ErrUnknownTenant`（租户已经删除）时返回 `mqueue.Permanent(err)`，直接进死信。消息只从 HTTP 请求（或带着租户的 ctx）里发送，不要在没有租户的 ctx 里发送要按租户处理的消息。

**开通一个租户**（以 `tenant_3` 为例）：

1. 在 MySQL 实例上建库：`CREATE DATABASE tenant_3 CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci`（开发环境见 `docker/mysql/01-tenants.sql`）。
2. 写进 `config/config.yaml` 的 `db_names`，再执行 `go run ./cmd/app migrate up --group business --database tenant_3` 建表（`make migrate` 会给所有库补上没执行的迁移）。
3. 发布新配置，重启应用和消费者。

`migrate up` 只认配置里的库。运行时不重启就要开通的租户用 `a.DB.AddDatabase("business", "cluster_1", "tenant_3")` 登记（只登记，不建库、不建表），建库、建表由开通流程自己做，同时把它写进配置，下次 `migrate up` 才会带上它。

## 约定

- 处理器写成 `func(w http.ResponseWriter, r *http.Request) error`，用 `mhttpx.Handle` 包装后注册路由，成功时用 `mhttpx.WriteJSON` 写响应。
- HTTP 处理器是 `entry` 包里 `HTTP` 的方法（不导出），service 的方法和命令行子命令也一样按动作命名：`list`、`get`、`create`、`update`、`delete`（service 里导出成 `List`、`Get`……）；输入输出类型也按动作命名，如 `CreateInput`、`ListQuery`、`ListOutput`。这些名字、界面文本、翻译和命令的帮助文字里都不要出现模块名（如 `Article`、`article`、`articles`）：`drugox module new` 按字符串替换模块名的各个词形，写进去会被一起换掉。命令名例外：`entry.Command` 的命令名就是模块名，生成新模块时正好换成新模块名。不导出的标识符也不要以小写的模块名开头（用 `gormRepo`、`record`，不用 `articleRepo`）：换成 `order_item` 这类名字后会带下划线。
- 错误用 `mhttpx` 的错误类型直接 `return`，响应是 RFC 9457 的 problem JSON：
  - `mhttpx.BadRequest`、`mhttpx.NotFound`、`mhttpx.Conflict` 等返回对应状态码，说明用 `mlang.T` 翻译；
  - 校验在 service 里做：规则写在输入类型的 `validate` 标签里，service 的方法用 `mvalid.Validate(ctx, in)` 校验，失败时返回 `*mvalid.Error`，HTTP 处理器原样返回，响应 422 和字段错误列表；
  - JSON 请求体用 `mhttpx.ReadJSON(r, &in)` 只解码，请求体为空、不是合法 JSON、有未知字段时响应 400；
  - 其他错误原样返回，响应 500，错误详情只写日志，不返回给客户端。
- 多个模块共用的项目级代码（如第三方服务的客户端、租户 ID 到库名的映射）放在 `internal/infra/<用途>/`，子包按用途命名，如 `internal/infra/sms`、`internal/infra/tenantdb`；不要建 common、util、platform 这类看名字不知道放什么的包。drugox 已经提供的直接用，不要再包一层，如取平台库用 `a.DB.MustDefault()`、取缓存用 `a.Cache.MustBin("tenant")`。`internal/infra/tenantdb` 是本项目骨架的一部分，样板 article 和 `drugox module new` 生成的模块都导入它，不要删。
- 模块的错误用 biz 包里的包级变量 `var ErrXxx = errors.New("<模块名>: ...")`，调用方用 `errors.Is` 判断；包装错误用 `%w`。
- 界面文本（响应里给人看的文字）用 `mlang.T` 翻译；同一原文需要按语境区分译文时用 `mlang.TC`，按数量区分单复数时用 `mlang.FormatPlural`。英文原文（含单数和复数形式）和 `mlang.TC` 的语境参数必须是字符串字面量。占位符写成 `{{.Name}}`，数据用 `map[string]any{"Name": name}` 传入。
- 日志用 `a.Log.Channel("<模块名>")` 取 logger，记录时用 `InfoContext(ctx, ...)` 这类带 ctx 的方法，日志会自动带上 request_id。默认只输出到控制台。在 `config/config.yaml` 的 `log.outputs` 中取消 `file` 配置块的注释，可同时写入 `runtime/logs/app.log`（JSON）。`serve` 和消费者进程要使用不同的日志文件。
- 代码注释用中文；导出的标识符都要有以名字开头的注释；错误信息字符串用英文、小写开头、不带句号。
- 提交前 `make check`，改了数据库相关代码再跑 `make test-integration`。

## 测试

- 单元测试不依赖外部服务，表驱动，断言用 testify。按层测：biz 的 usecase 用记录调用的假 `ArticleRepo`（见 `biz/article_test.go`）；service 直接调用方法，`ArticleRepo` 用 `biz/biztest` 的内存实现（见 `service/article_test.go`）；entry 的 HTTP 接口用 `httptest`，命令用 `ExecuteContext` 执行，同样用内存实现（见 `entry/http_test.go`、`entry/cmd_test.go`）；data 依赖数据库和缓存，用集成测试，缓存用 memory 驱动。
- 内存实现不分租户：entry 的测试用它的 `Tenant()` 检查入口有没有把租户放进 ctx，用 `Err` 模拟 `tenantdb.ErrUnknownTenant`。租户之间的隔离在 data 的集成测试里检查：建两个租户库，同一个 ID 在两个租户里各读到自己的数据和缓存。
- 用队列的模块同样按层测：`biz/biztest` 里放发送接口（和 Mailer 这类外部服务）的内存实现；entry 的处理函数直接调用，传入构造好的 `mqueue.TopicMessage`，用 `mqueue.IsPermanent` 检查哪些错误不再重试；data 的发送用假的生产者（实现 `Send` 的结构体）检查消息格式。模块根目录的 `wiring_test.go` 用 SQLite 上的数据库队列（`mqueue/database`，建表的 SQL 是 `database.Schema("sqlite")`）启动只有这个模块的应用，从 HTTP 接口发送、运行消费组，走一遍完整的流程，不依赖外部服务。见 `internal/module/webhook`、`internal/module/mail` 的测试。
- 需要 MySQL、Redis 的测试文件第一行写 `//go:build integration`，从环境变量 `DRUGOX_TEST_MYSQL_DSN`（不带库名）、`DRUGOX_TEST_REDIS_ADDR` 取连接信息，没设置就 `t.Skip`。
- 集成测试自己建随机名字的库、执行迁移建表（data 层直接用 mmigrate，`cmd/app` 执行 `migrate up` 命令），在 `t.Cleanup` 里删除；写 Redis 时用随机的 key 前缀并在结束时删除，不要 FLUSHDB、FLUSHALL。参考 `internal/module/article/data/article_integration_test.go` 和 `cmd/app/main_integration_test.go`。
- 租户库的名字由租户 ID 决定（`tenantdb.Database`），测试用随机的租户 ID。测试和开发环境用同一个 MySQL，不能用配置里的 `tenant_1`、`tenant_2`：`cmd/app` 的集成测试把配置文件复制到临时目录，把 `db_names` 那一行换成测试的租户库，改了这一行要同步改测试。
- 要用 Kafka 的集成测试在测试进程里起一个 kfake（`github.com/twmb/franz-go/pkg/kfake`，franz-go 自带的假 Kafka），每个测试一个，不连真的 Kafka，topic 和消费组互不影响；`cmd/app/main_integration_test.go` 把它的地址传给 `KAFKA_BOOTSTRAP_SERVERS`，再执行 `queue topic create --all`、`queue consumer create --all` 建 topic 和消费组。
- `make test-integration` 会启动 compose 里的 MySQL 和 Redis 并设置这两个环境变量；改过宿主机端口时传入 `make test-integration MYSQL_PORT=... REDIS_PORT=...`。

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
- [mhttpx](https://pkg.go.dev/github.com/qq1060656096/drugox/mhttpx)：处理器写法、RFC 9457 错误、请求体解析、中间件、鉴权接口
- [mvalid](https://pkg.go.dev/github.com/qq1060656096/drugox/mvalid)：按 validate 标签校验、校验提示语的翻译
- [mdb](https://pkg.go.dev/github.com/qq1060656096/drugox/mdb)：分组和连接、多租户切库（Use）的规则
- [mcache](https://pkg.go.dev/github.com/qq1060656096/drugox/mcache)：bin、key 格式、Remember、按租户隔离
- [mtenant](https://pkg.go.dev/github.com/qq1060656096/drugox/mtenant)：租户识别方式和配置
- [mlang](https://pkg.go.dev/github.com/qq1060656096/drugox/mlang)：翻译、带语境的翻译、复数、语言协商
- [mconfig](https://pkg.go.dev/github.com/qq1060656096/drugox/mconfig)：配置文件、`.env` 和 `${VAR}` 展开
- [mlog](https://pkg.go.dev/github.com/qq1060656096/drugox/mlog)：日志通道和输出
- [mjob](https://pkg.go.dev/github.com/qq1060656096/drugox/mjob)：模块的任务、任务日志、不做调度和加锁
- [mredis](https://pkg.go.dev/github.com/qq1060656096/drugox/mredis)：Redis 客户端
