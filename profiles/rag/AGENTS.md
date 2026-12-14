# drugox-rag 开发规范

本项目由 [drugox](https://github.com/qq1060656096/drugox) 的 rag profile 生成：使用 PostgreSQL、pgvector 和本地 Ollama 做文档检索和带引用的问答。应用内核、中间件、错误格式、翻译等都由 drugox 提供，项目里只写业务模块。

## 常用命令

```bash
cp .env.example .env   # 第一次运行前：本地环境变量（.env 不提交）
make up && make migrate # 启动本机数据库，执行迁移；先按 README.md 准备模型
make run               # 热重载运行（air），默认监听 :8080
make test              # 单元测试
make check             # 提交前检查：格式 + vet + lint + 单元测试
make build             # 编译到 bin/
make lang              # 从源码提取待翻译文本，更新翻译文件
make docker-build      # 构建生产镜像
make help              # 列出所有 make 目标
```

应用自带的命令行（`go run ./cmd/app <命令>`，编译后是 `bin/drugox-rag <命令>`）：

```bash
serve           # 启动 HTTP 服务，收到 SIGINT、SIGTERM 后优雅关闭
config check    # 加载并校验配置，打印生效的配置（敏感值打码）
module list     # 按注册顺序列出模块、它们依赖的模块和加的命令
route list      # 启动应用（不启动 HTTP），按路径列出所有路由和注册它们的模块
job list        # 按模块注册顺序列出所有模块的任务（app.Module 的 Jobs），名字是 <模块名>:<任务名>
job run <名字>  # 先用 job list 查看已注册的任务，再按名字执行一次（不启动 HTTP）；给 crontab、K8s CronJob 调用，失败时退出码非零
lang extract    # 提取待翻译文本（make lang 调用的就是它）
version         # 打印应用、drugox 和 Go 的版本
```

全局参数 `--config`（默认 `config/config.yaml`）、`--env-file`（默认 `.env`，不存在时忽略）。配置文件、`.env`、`translations/` 都相对当前目录查找，命令要在项目根目录执行。

自带命令的帮助、提示和报错有中英文两种，按环境变量 `DRUGOX_LANG`（`en`、`zh-CN`）、`drugox lang set` 保存的默认语言、系统语言的顺序决定，都没有时是英语；表格和模块的命令不受影响，脚本、CI 里要固定用英语时设 `DRUGOX_LANG=en`。

## 目录结构

```
cmd/app/main.go             入口：options() 的 Modules 里注册所有模块，app.Main 执行命令行
cmd/app/main_test.go        冒烟测试：用真实配置装配版本命令，不依赖外部服务
config/config.yaml          配置（提交），敏感值写成 ${VAR}，值放在 .env
.env.example                环境变量示例（提交），复制成 .env 使用（不提交）
.drugox.yaml                drugox new 写入：记录生成项目用的 profile，drugox module new 按它选样板（提交）
internal/infra/<用途>/      可选：多个模块共用的项目级基础设施，见「约定」
internal/module/<模块>/     业务模块，一个模块一个目录
internal/module/hello/      示例模块：GET /hello
  module.go                 Module()：模块名、嵌入的翻译、路由
  handler.go                处理器
  handler_test.go           处理器测试
  translations/zh-CN.toml   本模块的中文翻译
translations/               可选：项目级翻译，放模块外的文本，可以覆盖 drugox 和模块的翻译
```

内置的 HTTP 地址：`/healthz`（进程活着就返回 200）、`/readyz`（就绪检查），不要对公网开放。

## 知识库模块

`internal/module/rag` 装配 `ingest`、`query`、`data/pgstore` 和 `data/ollama`。`biz` 定义接口；新业务模块仍以 `hello` 为样板。所有片段准备完成后才开启替换事务。问答只引用当前命中，无依据不生成。不要把问题、原文或模型响应打进日志。

启动和导入命令见 [README.md](README.md)。迁移在 `migrations/default`；`make test-integration` 用真实临时 PostgreSQL 数据库。不在单元测试或启动时下载模型。

## 新增模块

1. 生成模块：`drugox module new <名字>`（按 `.drugox.yaml` 记录的 rag profile，以 `internal/module/hello` 为样板），或者照 `internal/module/hello` 手写。名字只用小写字母、数字、下划线，例如 `order_item`。
2. 在 `cmd/app/main.go` 的 `options()` 里，`Modules` 加上 `<名字>.Module()`，模块按注册顺序启动。模块用到别的模块时，在 `Requires` 里写上被依赖的模块名，并把被依赖的模块注册在前面，否则启动时报错。
3. 模块需要配置时，在 `config/config.yaml` 加一个和模块同名的顶层段，在模块的 `Boot` 里用 `a.Config.Decode("<名字>", &cfg)` 解码。顶层段只能是 drugox 的核心段和已注册的模块名，拼错会启动失败。
4. 写测试，`make check` 通过后再提交。

`app.Module` 的字段：`Name`（模块名，也是配置段名和建议的日志通道名）、`Requires`（依赖的模块名，必须注册在本模块前面）、`Translations`（嵌入的翻译目录，先 `fs.Sub` 到 `translations`）、`Boot`（启动时组装服务）、`Routes`（注册路由，拿到的是本模块独立的路由分组）、`Shutdown`（关闭时释放资源）、`Commands`（模块自己的子命令）、`Jobs`（模块的任务：跑完就结束，由系统定时任务调用 `job run <模块名>:<任务名>` 执行；任务名不带模块名，在本模块里不重复即可；同一个任务不能同时执行几份时在 `Run` 里自己加锁）。

## 约定

- 处理器写成 `func(w http.ResponseWriter, r *http.Request) error`，用 `mhttpx.Handle` 包装后注册路由，成功时用 `mhttpx.WriteJSON` 写响应。
- 处理器按动作命名：`handleGet`、`handleList`、`handleCreate`、`handleUpdate`、`handleDelete`，请求和响应类型带同样的前缀，如 `getQuery`、`getResponse`、`createRequest`。名字里不带模块名，包名已经说明是哪个模块。
- 错误用 `mhttpx` 的错误类型直接 `return`，响应是 RFC 9457 的 problem JSON：
  - `mhttpx.BadRequest`、`mhttpx.NotFound`、`mhttpx.Conflict` 等返回对应状态码，说明用 `mlang.T` 翻译；
  - JSON 请求体用 `mhttpx.Decode[T](r)` 绑定并校验，查询参数先填进结构体再用 `mvalid.Validate(ctx, v)` 校验，校验规则写在 `validate` 标签里，失败时响应 422 和字段错误列表；
  - 其他错误原样返回，响应 500，错误详情只写日志，不返回给客户端。
- 多个模块共用的项目级代码（如第三方服务的客户端）放在 `internal/infra/<用途>/`，子包按用途命名，如 `internal/infra/sms`；不要建 common、util、platform 这类看名字不知道放什么的包。drugox 已经提供的直接用，不要再包一层。没有共用代码时不建 `internal/infra`。
- 界面文本（响应里给人看的文字）用 `mlang.T` 翻译；同一原文需要按语境区分译文时用 `mlang.TC`，按数量区分单复数时用 `mlang.FormatPlural`。英文原文（含单数和复数形式）和 `mlang.TC` 的语境参数必须是字符串字面量。占位符写成 `{{.Name}}`，数据用 `map[string]any{"Name": name}` 传入。
- 日志用 `a.Log.Channel("<模块名>")` 取 logger，记录时用 `InfoContext(ctx, ...)` 这类带 ctx 的方法，日志会自动带上 request_id。
- 代码注释用中文；导出的标识符都要有以名字开头的注释；错误信息字符串用英文、小写开头、不带句号。
- 测试表驱动，断言用 testify；处理器用 `httptest` 测，参考 `internal/module/hello/handler_test.go` 和 `cmd/app/main_test.go`。
- 提交前 `make check`。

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
- [mhttpx](https://pkg.go.dev/github.com/qq1060656096/drugox/mhttpx)：处理器写法、RFC 9457 错误、请求体解析、中间件、鉴权接口
- [mvalid](https://pkg.go.dev/github.com/qq1060656096/drugox/mvalid)：按 validate 标签校验、校验提示语的翻译
- [mlang](https://pkg.go.dev/github.com/qq1060656096/drugox/mlang)：翻译、带语境的翻译、复数、语言协商
- [mconfig](https://pkg.go.dev/github.com/qq1060656096/drugox/mconfig)：配置文件、`.env` 和 `${VAR}` 展开
- [mlog](https://pkg.go.dev/github.com/qq1060656096/drugox/mlog)：日志通道和输出
- [mjob](https://pkg.go.dev/github.com/qq1060656096/drugox/mjob)：模块的任务、任务日志、不做调度和加锁
