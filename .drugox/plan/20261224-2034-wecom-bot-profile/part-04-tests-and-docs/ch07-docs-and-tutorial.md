---
id: ch07
title: 写项目说明、教程第 10 章，更新仓库文档
part: 4
depends_on: [ch05]
status: done
touches:
  - templates/profiles/wecom-bot/README.md.tmpl
  - templates/profiles/wecom-bot/README.en.md.tmpl
  - templates/profiles/wecom-bot/AGENTS.md.tmpl
  - templates/README.md
  - docs/tutorial/10-wecom-bot.md
  - docs/tutorial/10-wecom-bot.en.md
  - docs/tutorial/README.md
  - docs/tutorial/README.en.md
  - docs/tutorial/01-run.md
  - docs/tutorial/01-run.en.md
  - docs/tutorial/09-saas.md
  - docs/tutorial/09-saas.en.md
  - docs/README.md
  - docs/architecture.md
  - docs/guides/troubleshooting.md
  - cmd/drugox/README.md
  - README.md
  - README.en.md
  - AGENTS.md
verify:
  - 'go test -count=1 ./docs/ ./templates/'
  - 'go test -count=1 ./cmd/drugox/internal/cli/'
  - 'test -f docs/tutorial/10-wecom-bot.md && test -f docs/tutorial/10-wecom-bot.en.md'
  - '! grep -rnE "八种项目|the eight projects" README.md README.en.md docs'
---

## 目标

没用过的人照着教程第 10 章，先在终端里问出一个回答，再把机器人接进企业微信，然后换成自己的资料。仓库里说到 profile 的地方都包括 `wecom-bot`。

## 背景

- 文档用中文。只有根目录的 `README.md` 和 `docs/tutorial/` 有英文版 `<名字>.en.md`，标题层级一一对应，标题下第一行是切换语言的链接，由 `docs/docs_test.go` 检查。完整规则见仓库 `AGENTS.md` 的“文档”一节。
- 运行步骤只写在 profile 的 `README.md.tmpl` 的“示例”一节（英文版是 “Example”），教程让读者照着做，不抄一遍。
- 教程每章的小节依次是：目标、前提、步骤、进一步了解、相关概念，最后一行是上一章、下一章。写法照 `docs/tutorial/09-saas.md`。
- 项目的命令：`bot ask "<问题>"` 在终端里问；`bot run` 连企业微信，一直运行。`make ask q="…"` 和 `make run` 是同样的两个。配置在 `config/config.yaml` 的 `bot` 段，密钥 `WECOM_BOT_ID`、`WECOM_BOT_SECRET` 在 `.env`。项目没有 HTTP 服务、数据库、`Dockerfile`。
- 实测过的事实，要照实写进文档：
  - Codex 的 `--sandbox read-only` 写不了文件，但能读到资料目录以外的文件，包括项目的 `.env`。
  - 所以 CLI 要换一个系统账号执行。这个账号读不到机器人的 `.env`，只放可以公开的资料。只把整个机器人换成单独的账号不够：CLI 和机器人是同一个账号时照样读得到。
  - 换账号只改配置：`[sudo, -u, botagent, timeout, "290", codex, exec, …]`。要带 `timeout`：普通账号一般没有权限结束 `sudo` 启动的进程，要让它自己到时间结束，而且要比 `agent.timeout` 短。

## 步骤

- [x] 7.1 `README.md.tmpl` 和 `README.en.md.tmpl`：
  - 这个项目是什么，一张图画出消息怎么走：企业微信用户、智能机器人、长连接、`bot run`、agent CLI，再原路返回。
  - 要求：Go，加上装好并登录过的 Codex。没有别的服务。
  - “示例”一节：`bot ask` 问两个能在示例文档里核对的问题，再问一个文档里没有的；建机器人，填 `.env`，执行 `bot run`，单聊和群里各问一次。
  - 换资料、换 CLI、每个配置项的意思、规则（记几轮、排队、超时、支持哪些消息）。
  - “上线前”一节：CLI 换账号执行；一个机器人只能有一个进程连着；一份 systemd 的例子，用 `Restart=on-failure`。
- [x] 7.2 `AGENTS.md.tmpl`：目录、`bot` 模块的文件各管什么、怎么测（假的 CLI 和 `iwecomtest`）、改了界面文字要做什么、为什么 `Boot` 里不能连企业微信。
- [x] 7.3 教程第 10 章，中英文各一份，文件名 `10-wecom-bot`：
  - 步骤：生成项目并用 `bot ask` 跑通；在企业微信后台建智能机器人，选 API 模式和长连接，拿到 BotID 和 Secret；填 `.env`，执行 `bot run`，单聊和群里提问；换成自己的资料；换成别的 CLI；上线。
  - 讲清楚三件事：为什么 `bot run` 只能跑一个；为什么 CLI 出错时不把它的输出发给用户；为什么 CLI 要换账号执行。
  - 后台页面上的名字以官方文档为准，链接过去：[概述](https://developer.work.weixin.qq.com/document/path/101039)、[长连接](https://developer.work.weixin.qq.com/document/path/101463)。没有在真实后台上核对过的地方不写成肯定的说法，第 8 章会核对。
- [x] 7.4 仓库文档：
  - `cmd/drugox/README.md`：“创建项目”的表加一行；说到 `hello` 没有数据库、不接受 `--db` 等参数、不能 `module new` 的几处补上它，写明它没有 `serve`。
  - `templates/README.md`：profile 表加一行；说到 `hello` 没有数据库、不分层、名单里条目多的地方补上它。
  - `AGENTS.md`（仓库的）：没有数据库的 profile、不分层的模块、以 `i` 开头的包名，三处补上 `wecom-bot`、`bot`、`iagent`、`iwecom`。
  - `docs/architecture.md`、`docs/guides/troubleshooting.md`：说到 `hello` 没有数据库的地方补上它。注意它有 `internal/infra/`，和 `hello` 不同。
  - `docs/README.md`、`README.md`、`README.en.md`：教程加第 10 章，profile 的个数和说明改对，三份一起改。
  - `docs/tutorial/README.md`、`README.en.md`：目录加一行，开头“最后两章各换一个场景”改对。`01-run` 的个数改对，`09-saas` 的末尾加下一章。
- [x] 7.5 搜一遍过时的说法：`grep -rnE 'hello.{0,30}(没有数据库|no database)|八种|八个|eight' --include='*.md' README.md README.en.md docs cmd templates AGENTS.md`，逐条看要不要补上 `wecom-bot`。

## 不要做

- 不改代码、配置和 `knowledge/`。发现文档和代码对不上时，在这个文件的末尾写明，停下来告诉用户。
- 不承诺没做的功能。
- 不在文档里放真的 BotID、Secret、企业名称和截图。

## 怎么算做完

- `./docs/`：链接有效，中英文一一对应。`./templates/`、`./cmd/drugox/internal/cli/`：改了 profile 里的说明后，对照和生成仍然通过。
- 两份教程都在，没有“八种项目”的旧说法。

## 做的时候发现的

- `docs/guides/upgrade.md` 第 86 行写着“另外 `hello` 没有数据库”，没有提 `wecom-bot`。这句话本身没有错，文件又不在 `touches` 里，没有改。
- `config check` 只检查段名和 drugox 自己的段，不检查 `bot` 段的值，模块在 `Boot` 里才检查。README 照这样写了。`cmd/app/main_test.go` 的注释说它检查“每一项都合规”，和实际不一样，代码没有动。
- `docs/architecture.md` 和各份 README 里不带 `Dockerfile` 的理由写成“要执行本机装好、登录过的 CLI”，照 `templates/profiles_test.go` 的注释。
- 第 8 章要核对的：后台页面的名字；换账号的几条命令（`useradd`、`visudo`、`codex login`）和 systemd 的例子，都没有在 Linux 上执行过；官方文档“接收消息”那一页写流式回复最多等 6 分钟，说的是回调方式，长连接那一页是 10 分钟，代码和文档用的是 10 分钟。
