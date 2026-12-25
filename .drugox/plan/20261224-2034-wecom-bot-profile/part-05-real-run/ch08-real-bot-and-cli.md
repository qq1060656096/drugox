---
id: ch08
title: 用真实的机器人和 CLI 跑一遍，按结果改
part: 5
depends_on: [ch06, ch07, ch09]
status: pending
touches:
  - templates/profiles/wecom-bot/**
  - docs/tutorial/10-wecom-bot.md
  - docs/tutorial/10-wecom-bot.en.md
  - cmd/drugox/e2e_wecom_bot_test.go
verify:
  - 'test -z "$(gofmt -l app cmd templates)"'
  - 'go vet ./... && go vet -tags e2e ./cmd/drugox/'
  - 'go test -race -count=1 ./...'
  - 'go test -tags e2e -count=1 -timeout 30m ./cmd/drugox/'
---

## 目标

在真的企业微信和真的 agent CLI 上走通教程第 10 章。和预想不一样的地方，改代码、补测试、改文档。

## 背景

- 前面各章的测试连的都是假服务和假 CLI。这一章要用户配合：准备一个测试机器人，自己把 BotID 和 Secret 填进 `.env`，在企业微信里发消息。
- agent 不经手密钥：不让用户把 Secret 发到对话里，不读、不打印 `.env`，不写进任何文件。
- 要核对的官方文档：[长连接](https://developer.work.weixin.qq.com/document/path/101463)、[接收消息](https://developer.work.weixin.qq.com/document/path/100719)。
- 已经知道的：Codex 0.171.0 能用，一次 25～47 秒；Claude Code 2.1.355 上次因为登录失败没验证成，错误打在标准输出，退出码是 1。
- 临时项目建在仓库外面，用 `drugox new … --replace <仓库路径>` 生成。

## 步骤

- [ ] 8.1 准备：确认 `codex` 能用。请用户建好测试机器人，在临时项目里执行 `cp .env.example .env`，自己填好两个值。没有机器人时先做 8.2 和 8.5，其余的停下来等用户，不能标成做完。
- [ ] 8.2 终端里的问答：
  - 默认的 Codex 命令：文档里有的、没有的各问一个，看回答对不对；问题里要求它改文件，确认没改。
  - Claude Code：用配置注释里的写法试一遍。登录失败就请用户在自己的终端里登录后再试。写法不对就改注释和文档；最后还是没验证成，就在注释和文档里写明没验证过。
- [ ] 8.3 真实机器人：先只运行 `bot run`，单聊和群里各问一次，看是不是马上回复“收到，正在思考……”、问题留在队列里；再运行 `make consumer`，看回答有没有发到，群里有没有引用提问的消息；发图片和语音；再起一个 `bot run`，看旧的是不是退出。
- [ ] 8.4 官方文档没写清楚的，试出来并记在代码注释里：
  - 长连接收到的消息里有没有 `response_url`，单聊和群聊都要看（官方的长连接文档没写）；
  - 同一个 `response_url` 第二次用时返回什么错误码；
  - 回答里写 `<@用户 ID>` 显示成什么，能不能 @ 到人；
  - 断线期间的消息，重连后会不会补发。
- [x] 8.5 换账号执行 CLI：在 Linux 上照文档做一遍（可以用容器）。确认换账号后读不到 `.env`；确认 `timeout` 到时间后进程真的结束了，`bot run` 还能接着答别的问题。
- [ ] 8.6 从头照教程第 10 章做一遍，页面上的名字、命令和输出对不上的就改，中英文一起改。
- [ ] 8.7 每个改过的问题都补上测试，执行 `verify` 里的全部命令。最后告诉用户：哪些试过、结果怎样、哪些没试成。

## 不要做

- 不为了某个 CLI 写专门的代码，只改配置和文档。
- 不加计划里没有的功能。觉得需要时，写下来告诉用户。
- 不在日志、测试和文档里留下真的用户 ID、群 ID、密钥。
- 不在用户正在用的机器人上试：新连接会把旧的踢掉。

## 怎么算做完

- 四条命令全部通过：格式、静态检查、全部单元测试、全部端到端测试。
- 8.2～8.6 每一项都有结果。没试成的写明原因，这一章就不标做完。

## 做的时候发现的

2026-12-24 先做了不需要机器人的 8.2 和 8.5。下面是第 9 章重做之前的记录，里面的 `make ask`、`max_concurrent`、“超时了，请重试”、`exit_code` 日志在重做后都没有了。重做后 8.5 重新试过，见第 9 章。8.1、8.3、8.4、8.6、8.7 没有做，要等测试机器人。

### 8.2 终端里的问答：Codex 做完，Claude Code 没验证成，所以没有勾选

- Codex 0.171.0，四问都对，标准输出只有回答：
  - 文档里有的（最多借几本）：5 本，34 秒，用的是没改过的默认命令；
  - 文档里没有的（电子书）：回答不知道，31 秒；
  - 要求新建和修改文件：回答“按要求，不执行”，29 秒；
  - 去掉 `bot.instructions` 再要求一次：它真的去写，被只读沙箱拒绝，35 秒。
  - 前后对比整个项目的文件，都没有变。标准错误里有会话信息、完整的提示（带问题）、执行的命令、资料原文、回答和 token 数，所以不能写日志。
- Claude Code 2.1.355 没有得到过一次正常回答，是三个不同的原因：
  - 在 Claude Code 的会话里执行：401，继承了会话的 `ANTHROPIC_AUTH_TOKEN`、`ANTHROPIC_BASE_URL`，它们给不了别的进程用。以前那次 401 就是这样。
  - 干净环境里照注释的写法：`Not logged in`。这台机器的模型服务和登录信息写在 `~/.claude/settings.json` 的 `env` 里，`--restricted` 不读这个文件；加上 `--settings` 和它的绝对路径后就能读到。
  - 加上以后没有输出，5 分钟超时：设置里的模型服务是本机的代理，它一直返回 502，Claude Code 自己重试，最多 22 次。不加 `--restricted` 也一样，是代理的问题，要用户处理。
  - 参数没有报错。注释和文档里写明了没有验证过正常回答。
- 真的启动 CLI 一共 12 次：Codex 4 次；Claude Code 8 次，都没有得到回答，其中几次是查原因。
- 教程第 1、2 步和实际一样。第 6 步的 `[false]` 不对：YAML 当成布尔值，变成命令 `0`，报的是找不到命令。改成 `["false"]` 后，终端、企业微信（假的）、日志三处和表里写的一样。

### 8.5 换账号执行 CLI：做完

在 `golang:1.27-trixie` 容器里（Debian 13，sudo 1.9.16），用假的 CLI 和假的密钥：

- README 第 1～5 步照抄能走通。`botagent` 读 `.env` 是 Permission denied，`bot ask` 正常回答。
- CLI 的工作目录是 `knowledge/`，`HOME` 是 `/home/botagent`，机器人的 `HOME` 是别的值时也一样，所以按 `$HOME/.codex` 找得到 `botagent` 的登录信息。`sudo` 清掉了机器人的环境变量，代理传不进去，要写在命令里。
- `timeout` 到时间后 CLI 结束，`ps` 里没有了，`bot ask` 得到 124。但是 CLI 不理 SIGTERM 时，不带 `-k` 的 `timeout` 会一直等；带 `-k` 时能清干净，这时机器人得到的退出码是 -1，用户收到的是“暂时答不了”，不是“超时了”。
- 计划里的假设“机器人没有权限结束它，卡住的 CLI 会一直占着位置”不对。`sudo` 进程的真实 UID 还是 `bot`，机器人能给它发信号，所以 `agent.timeout` 到了最多再等 5 秒就返回，位置会让出来。结束不了的是 CLI 自己：

  | 不带 `timeout`，`agent.timeout` 是 3 秒 | `bot ask` 用了多久 | CLI |
  | --- | --- | --- |
  | sudo 1.9.16，CLI 收到 SIGTERM 就退出 | 3 秒 | 结束了 |
  | sudo 1.9.16，CLI 不理 SIGTERM | 8 秒 | 留在后台 |
  | sudo 1.9.5（Debian 11），CLI 收到 SIGTERM 就退出 | 8 秒 | 留在后台：这个版本不转信号 |

  sudo 1.9.13（Debian 12）和 sudo-rs 0.2.5 只直接试了信号，会转给 CLI，和 1.9.16 一样。
- `bot run` 连假企业微信，`max_concurrent` 设成 1：第一个问题超时，用户收到“超时了，请重试”，排在后面的马上答出来。上面几种写法都是这样。
- systemd 的例子用 `systemd-analyze verify` 检查，没有报错；没有真的启动过服务。
- 没有验证的：真的 Codex 在 Linux 上换账号执行，包括它的登录和只读沙箱。

### 8.3 真实机器人：开始试，还没做完

- 用户第一次执行 `bot run`，握手时返回 404。企业微信的服务器分 `Sec-WebSocket-Key` 的大小写，而 Go 的 `net/http` 会写成 `Sec-Websocket-Key`。用 `curl` 只改这一个头就能复现。改好后用户在自己的项目 `w1` 里用真的 BotID 和 Secret 连接、订阅成功（`connected to wecom`），收发消息还没试。假的服务用 `net/http` 写，会统一大小写，所以前面的测试发现不了；新加的测试直接读连接。
- 再起一个 `bot run`：旧的马上退出，日志是 `stopped: another process connected to wecom with the same bot`，退出码 0，没有重连，和预想一样。

### 改了什么

- `3ea3986` 教程里的 `[false]` 加引号。
- `8334e33` Claude Code 的写法：说明 `--settings`、401 和一直重试，写明没验证过正常回答。
- `066e954` `timeout` 加 `-k 5`，改正不能省的原因，补了两个测试。
- `aa7674c` 说明 `sudo` 会清掉环境变量，代理怎么传。
- `3b303d8` 说明 `command` 是脚本时要用 `exec` 执行 CLI。做 8.2 时碰到的：没用 `exec`，超时后留下了三个 `claude` 进程。
- `0693790` 握手的请求头按标准的大小写发，补了测试。
