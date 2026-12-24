---
id: ch09
title: 按 queue 的结构重做 wecom-bot，问题经过队列处理
part: 6
depends_on: [ch07]
status: done
touches:
  - templates/profiles/wecom-bot/**
  - templates/layout_test.go
  - templates/profiles_test.go
  - templates/doc.go
  - templates/README.md
  - cmd/drugox/README.md
  - cmd/drugox/e2e_wecom_bot_test.go
  - cmd/drugox/internal/cli/*.go
  - cmd/drugox/internal/cli/translations/zh-CN.toml
  - docs/**
  - README.md
  - README.en.md
  - AGENTS.md
verify:
  - 'test -z "$(gofmt -l cmd templates)"'
  - 'go vet ./templates/... ./cmd/... && go vet -tags e2e ./cmd/drugox/'
  - 'go test -race -count=1 ./templates/... ./cmd/... ./docs/'
  - 'go test -tags e2e -count=1 -timeout 30m -run "TestE2EWeComBot" ./cmd/drugox/'
---

## 目标

`wecom-bot` 的目录和文件命名和 `queue`、`lite`、`standard` 一样，示例简单到一眼能看完。
问题先进队列，由消费者执行 CLI 再回答。非测试代码从 1920 行减到 600 行左右。

## 背景

- 样子照 `templates/profiles/queue/internal/module/bookimport`：没有自己的表，只有 `entry` 和 `service`，消费者在 `entry/consumer.go`。
- 公共文件（`Makefile.tmpl`、`go.mod.tmpl`、`AGENTS.md.tmpl`、`migrations/`、`docs/agent/` 等）和 `queue` 一字不差，`templates/profiles_test.go` 会对照。
- 企业微信的消息里带 `response_url`：往里 POST 一次就能回答，不走长连接，1 小时内有效，只能用一次；群里会自动引用提问人的消息。见[主动回复消息](https://developer.work.weixin.qq.com/document/path/101138)。
- 一个机器人只能有一条长连接，`Boot` 里不能连。
- 握手的请求头要写成 `Sec-WebSocket-Key`，不然企业微信返回 404（提交 0693790），重做后要保留。

## 步骤

- [x] 9.1 公共文件换成和 `queue` 一样的，删掉写死的那几份
- [x] 9.2 `iagent` 只留：执行命令、超时、退出码、去掉密钥的环境变量
- [x] 9.3 `iwecom` 只留：连接、订阅、心跳、重连、被踢掉就退出；加上用 `response_url` 回答的 `Reply`
- [x] 9.4 `bot` 模块分成 `entry`、`service`：`bot ask`、`bot run`、消费组 `bot.answerer`
- [x] 9.5 生成器：和 `queue` 一样默认用数据库队列；检查名单里去掉给它开的例外
- [x] 9.6 README（中英文）、教程第 10 章（中英文）、仓库文档
- [x] 9.7 端到端测试：假 CLI 加假企业微信

## 不要做

- 不记前几轮问答，不刷新已用时间，不写自己的排队。
- 不 @ 人：智能机器人的接口不支持，用自动引用代替。
- 不把问题、回答、`response_url` 写进日志。

## 怎么算做完

- 四条命令全部通过：格式、静态检查、单元测试和文档检查、端到端测试。
- `flatModules` 里没有 `wecom-bot`。

## 做的时候发现的

- 非测试代码从 1920 行减到 747 行，其中代码约 535 行，其余是注释和空行。省不掉的是：连接、重连、心跳、握手请求头和 `response_url`。
- `NoHTTP` 没有删，含义改成“模块没有 HTTP 接口”：不然 `drugox new` 完会提示 `make run` 监听 8080，对机器人没有用。
- 在终端按 Ctrl+C 时，信号发给整个前台进程组，CLI 会跟着被打断。所以 CLI 放进单独的进程组，消费者停止时先答完手上的问题。用到了 Unix 的进程组，不支持 Windows。
- 用真的 Codex 问了一次：回答正确，30 秒。
- 换账号执行 CLI 在 Debian 13 的容器里重新试过（sudo 1.9.16，假的 CLI）：正常回答；读 `.env` 是 Permission denied；`timeout -k` 和 `agent.timeout` 到时间后都没有留下进程。
- 没有验证的：真的企业微信（`response_url`、群里自动引用、`<@用户 ID>`），留给第 8 章。
