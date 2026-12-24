---
id: ch06
title: 写端到端测试：假 CLI 加假企业微信
part: 4
depends_on: [ch05]
status: done
touches:
  - cmd/drugox/e2e_wecom_bot_test.go
verify:
  - 'test -z "$(gofmt -l cmd)"'
  - 'go vet -tags e2e ./cmd/drugox/'
  - 'go test -tags e2e -count=1 -timeout 30m -run "TestE2EWeComBot|TestE2EHello" ./cmd/drugox/'
---

## 目标

从 `drugox new` 开始，真的生成一个 `wecom-bot` 项目，编译、运行，确认 `bot ask` 和 `bot run` 都能用。不需要真的机器人和 agent CLI，CI 上也能跑。

## 背景

- 端到端测试带标签 `e2e`，在 `cmd/drugox/`。现成的函数在 `cmd/drugox/e2e_test.go`：`newProject`、`check`、`build`、`edit`、`write`、`read`、`app`、`appFails`、`waitFor`；`start(env, args...)` 在后台运行一个命令，返回的 `proc` 有 `output()`、`stop()`（发 `SIGINT`）、`exited` 和 `err`。写法照 `cmd/drugox/e2e_examples_test.go` 的 `TestE2EHello`。
- 项目里的 `internal/infra/iwecom/iwecomtest` 在这里用不了：它在 `internal` 目录下，外面的包不能导入。所以在这个测试文件里用 `github.com/coder/websocket` 写一个最小的假服务，它已经在根目录的 `go.mod` 里。
- 协议里用得到的：连上后收到 `aibot_subscribe`，回 `{"headers":{"req_id":"同一个"},"errcode":0,"errmsg":"ok"}`；发 `aibot_msg_callback`，`body` 里有 `msgid`、`chattype`、`chatid`、`from.userid`、`msgtype`、`text.content`；收到 `aibot_respond_msg` 后也回一个同样的回执；`ping` 也要回。踢掉时发 `aibot_event_callback`，`body.event.eventtype` 是 `disconnected_event`，再断开。
- 假 CLI 是一个 shell 脚本，配置里写它的绝对路径：CLI 在 `knowledge/` 目录里运行。

## 步骤

- [x] 6.1 `TestE2EWeComBot`：生成项目，`check`、`build`。`.drugox.yaml` 里是 `db: none`；`app --help` 里有 `bot`，没有 `serve`；写了 `--db mysql` 时报错，什么都不生成。
- [x] 6.2 把 `config/config.yaml` 里的 `agent.command` 换成假脚本。脚本把标准输入存进一个文件，在标准错误打几行过程，在标准输出打一句回答。`bot ask` 的标准输出只有这句回答；存下来的内容里有配置的要求和问题；脚本的工作目录是 `knowledge`。再换成退出码为 1、在标准输出打错误的脚本，`bot ask` 失败。
- [x] 6.3 用环境变量 `WECOM_BOT_URL`、`WECOM_BOT_ID`、`WECOM_BOT_SECRET` 让 `bot run` 连假服务：
  - 订阅的帧里有填的 BotID 和 Secret；
  - 群里问一句，先收到没结束的回复，最后收到完整回答；
  - 同一个人接着问，脚本收到的内容里有上一轮的问答；
  - 脚本执行 `env`，结果里没有 Secret；
  - `bot run` 的输出里没有 Secret。
- [x] 6.4 两种结束：
  - 假服务踢掉它，进程自己退出，退出码是 0，没有再连；
  - 另起一个，脚本还没答完时发 `SIGINT`，假服务收到“机器人正在重启”那条回复，进程退出码是 0。

## 不要做

- 不改已有的端到端测试和 `e2e_test.go`。
- 不连外网，不用真的 agent CLI。
- 不为了测试给应用加后门。

## 怎么算做完

- 生成、编译、问答、被踢掉、正常退出，都在真的跑起来的程序上通过。
- `TestE2EHello` 一起跑，确认另一个没有数据库的 profile 没受影响。
