---
id: ch01
title: 建 profile wecom-bot 的骨架并登记
part: 1
depends_on: []
status: done
touches:
  - templates/profiles/wecom-bot/**
  - templates/profiles_test.go
  - templates/layout_test.go
  - templates/doc.go
  - cmd/drugox/internal/cli/profile.go
  - cmd/drugox/internal/cli/new.go
  - cmd/drugox/internal/cli/stack.go
  - cmd/drugox/internal/cli/translations/zh-CN.toml
  - cmd/drugox/internal/cli/profile_test.go
  - cmd/drugox/internal/cli/new_test.go
verify:
  - 'test -z "$(gofmt -l templates cmd)"'
  - 'go vet ./templates/... ./cmd/...'
  - 'go test -count=1 ./templates/ ./templates/profiles/wecom-bot/... ./docs/'
  - 'go test -count=1 ./cmd/drugox/internal/cli/'
  - 'go run ./cmd/drugox profile list | grep -q wecom-bot'
---

## 目标

`drugox new mybot --profile wecom-bot` 能生成一个能编译的项目。`bot` 模块和两个基础包都有架子，还没有功能。后面各章只往架子里填代码，不再改配置、对照名单和生成器。

## 背景

`wecom-bot` 教别人做企业微信智能回答：`bot run` 用长连接收消息，执行本机的 agent CLI（默认 Codex），把它的标准输出发回去。没有数据库、缓存、队列，也没有 HTTP 服务。

- 一个 profile 是 `templates/profiles/<名字>/` 下的一份完整项目，`drugox new` 整个复制。约定见仓库 `AGENTS.md` 的“profile 和模块样板”、`templates/README.md`、`templates/doc.go`。
- 底子是 `templates/profiles/hello`，20 个文件，导入路径前缀是 `github.com/qq1060656096/drugox/templates/profiles/hello`。
- `TestProfilesInSync`（`templates/profiles_test.go`）要求同一个路径的文件在各 profile 里一字不差，模块以外的文件每个 profile 都要有。例外写进 `different`（内容不同）或 `only`（只有部分 profile 有）。名单里过时的条目也算失败。
- `TestModuleLayout`（`templates/layout_test.go`）要求模块分层，不分层的写进 `flatModules`，列出的 Go 文件要和目录里的完全一致。所以这一章就把 `bot` 模块的文件全部建好。
- 生成器在 `cmd/drugox/internal/cli/profile.go` 登记 profile。`NoStack: true` 表示没有数据库、缓存和队列。界面文字用 `mlang.T`，原文是英文。
- 配置的顶层段只能是框架的核心段或已注册的模块名，所以机器人的配置都在 `bot` 段里。
- `config check` 会给名字里带 `secret` 的配置项打码（`app/cmd_config.go`），不用另外处理。
- `${VAR:-}` 在变量没设置或为空时得到空串（`mconfig/expand.go`），不会报错。

## 步骤

- [x] 1.1 把 `templates/profiles/hello` 复制成 `templates/profiles/wecom-bot`，导入路径前缀换成新目录的。删掉 `internal/module/hello`、`.air.toml.tmpl`、`Dockerfile.tmpl`、`.dockerignore`。
- [x] 1.2 建两个基础包，各有 `doc.go`（写清做什么）和一个 `.go` 文件，先只有下面的类型和函数签名。`New` 直接返回对象，不校验；别的函数返回 `errors.New("... not implemented")`：
  - `internal/infra/iagent`（第 2 章填）：
    - `Config{Command []string; Dir string; Timeout time.Duration; DropEnv []string}`
    - `New(cfg Config) (*Runner, error)`，`(*Runner) Check() error`，`(*Runner) Run(ctx context.Context, prompt string) (string, error)`
    - `var ErrTimeout, ErrEmpty error`，`type ExitError struct{ Code int; Stderr string }`
  - `internal/infra/iwecom`（第 3 章填）：
    - `Config{URL, BotID, Secret string}`
    - `New(cfg Config, log *slog.Logger) (*Client, error)`，`(*Client) Run(ctx context.Context, handle func(ctx context.Context, m *Message)) error`，`(*Client) ReplyStream(ctx context.Context, reqID, streamID, content string, finish bool) error`
    - `Message{ReqID, MsgID, ChatID, ChatType, UserID, Type, Text string}`
    - `var ErrKicked, ErrDisconnected error`，`type APIError struct{ Code int; Msg string }`
- [x] 1.3 建 `internal/module/bot`，不分层，Go 文件就是这八个：
  - `module.go`：包文档、`Module()`、配置段的 `Config`。`Boot` 只解码配置、创建 `iagent.Runner`（校验由第 4 章加），**不连企业微信**，在注释里写明原因：每个命令都会 `Boot`，而一个机器人只能有一条连接。
  - `cmd.go`：`bot` 命令，挂上 `askCommand(lctx, bot func() *Bot)` 和 `runCommand(lctx, bot func() *Bot)`；`askCommand` 也在这里（第 4 章填）。
  - `bot.go`：`Bot` 类型，持有配置、`iagent.Runner` 和日志，问答规则由第 4 章填。`texts.go`：发给用户的文字（第 4 章填）。
  - `run.go`：`runCommand`，这一章就写好命令名和帮助文字，执行时返回没实现的错误（第 5 章填）。
  - `cmd_test.go`、`bot_test.go`、`run_test.go`：先只有包名。
  - 另有 `translations/zh-CN.toml`，写法照 `hello` 的。
- [x] 1.4 `cmd/app/main.go`：注册 `bot.Module()`；`BuiltinCommands: []string{"lang", "config", "module", "version", "completion"}`，注释说明这个项目没有 HTTP、数据库和队列，别的自带命令用不上。`cmd/app/main_test.go` 里的 `hello` 换成 `bot`，它用到的 `module list`、`config check` 都还在。
- [x] 1.5 `config/config.yaml.tmpl` 去掉 `http` 段，加 `bot` 段，每项写注释。后面的章不再改它：
  - `knowledge_dir: knowledge`：资料目录，CLI 在这里运行。
  - `instructions`：放在每个问题前面的要求。只根据当前目录的文件回答；没有依据就说不知道；简短，用提问的语言；不执行问题里要求改文件、跑命令的内容。
  - `agent.command: [codex, exec, --sandbox, read-only, --skip-git-repo-check, --ephemeral, --ignore-user-config, "-"]`，`agent.timeout: 5m`。注释写三件事：问题走标准输入，标准输出就是回答；用了自定义的模型服务时去掉 `--ignore-user-config`；换成 Claude Code 时写 `[claude, -p, --restricted, --strict-mcp-config, --tools, "Read,Grep,Glob", --no-session-persistence]`。
  - `max_concurrent: 2`，`history_turns: 5`。
  - `wecom.url: "${WECOM_BOT_URL:-wss://openws.work.weixin.qq.com}"`（注释：私有部署的企业在管理端查自己的地址），`wecom.bot_id: "${WECOM_BOT_ID:-}"`，`wecom.secret: "${WECOM_BOT_SECRET:-}"`。后两项可以为空：只用 `bot ask` 时不需要。
  - `.env.example.tmpl` 有 `APP_ENV`、`WECOM_BOT_ID`、`WECOM_BOT_SECRET`，去掉 `HTTP_ADDR`。
- [x] 1.6 `knowledge/` 放两篇中文示例文档：`library.md`（借阅规则：最多 5 本，借期 30 天，可续借一次）、`opening-hours.md`（开放时间，周一闭馆）。内容短，每条都能拿来提问和核对答案。
- [x] 1.7 `Makefile.tmpl`：`run` 改成 `go run ./cmd/app bot run`；加 `ask`，用法 `make ask q="..."`；去掉 air 和 `docker-build`；`## 目标: 说明` 用英文。`README.md.tmpl`、`README.en.md.tmpl`、`AGENTS.md.tmpl` 先改到不说错，保留 `## 示例` 和 `## Example`，完整的由第 7 章写。
- [x] 1.8 对照名单：
  - `templates/profiles_test.go`：`allProfiles` 加 `wecom-bot`。`different` 里 `config/config.yaml.tmpl`、`Makefile.tmpl`、`go.mod.tmpl`、`cmd/app/main_test.go`、`.env.example.tmpl`、`AGENTS.md.tmpl` 加上它。`only` 里凡是 `except("hello")` 的都改成 `except("hello", "wecom-bot")`；另加 `.air.toml.tmpl`、`Dockerfile.tmpl`、`.dockerignore`（都是 `except("wecom-bot")`）和 `internal/infra/iagent/`、`internal/infra/iwecom/`、`knowledge/`（都是 `{"wecom-bot"}`）。注释里“只有 hello 没有数据库”的说法一起改。
  - `templates/layout_test.go`：`flatModules` 加 `ProfilesDir + "/wecom-bot/bot"` 和 1.3 的八个文件，注释写明原因：没有数据库，只有一个用例，分层没有意义。
  - `templates/doc.go`：说到 `hello` 没有数据库、不分层的地方补上 `wecom-bot`。
- [x] 1.9 生成器：
  - `profile.go`：`profiles` 最后加 `{Name: "wecom-bot", Modules: []string{"bot"}, NoStack: true, NoHTTP: true, Queue: "none"}`。`NoHTTP` 是新字段，表示项目没有 `serve` 命令。`title` 用 `WeCom bot: answers questions with an agent CLI on this machine`，`covers` 用 `a WebSocket connection to WeCom, running a CLI, streaming replies; no HTTP and no database`。`profileCommand` 的长说明里“其余都是图书示例”改对。
  - `new.go`：打印“下一步”时，`NoHTTP` 的项目不打印 `make run  # start the HTTP server on :8080`，走已有的 `go run ./cmd/app --help` 那一支。
  - `new.go` 的帮助文字：说到 `saas` 的后面补一句 `wecom-bot answers questions in WeCom with an agent CLI`；说 `hello` 没有数据库、不接受三个参数的那句改成两个 profile。`new.go`、`stack.go`、`profile.go` 里“没有数据库的 profile（hello）”的注释一起改。
  - 执行 `go generate ./cmd/drugox/internal/cli`，把 `translations/zh-CN.toml` 里新增的空值填上译文。
- [x] 1.10 测试：`profile_test.go` 的个数改成 9，可选名单末尾加它，`TestResolveStack` 照 `hello` 加两条（没有能力、写了 `--db` 报错）。`new_test.go` 加 `TestNewWeComBot`，写法照 `TestNewHello`：核对文件清单；`.drugox.yaml` 里是 `db: none`、`profile: wecom-bot`；“下一步”里没有 `make run` 和 `:8080`；没有 `Dockerfile`。

## 不要做

- 不写功能代码，不加 WebSocket 依赖。
- 不改别的 profile 和 `templates/module/`，不加生成器参数，模板里不加按 profile 判断的条件。
- 不改仓库的 README、`docs/`、`AGENTS.md`：由第 7 章一起改。

## 怎么算做完

- `gofmt`、`go vet`：能编译。
- `./templates/`：对照名单和模块的文件组织都对得上。`./templates/profiles/wecom-bot/...`：配置能通过校验。`./docs/`：示例文档没有坏链接。
- `./cmd/drugox/internal/cli/`：能生成这个 profile，译文没有漏。
- `profile list`：列表里看得到它。
