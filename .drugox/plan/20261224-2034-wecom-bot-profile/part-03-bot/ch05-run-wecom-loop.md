---
id: ch05
title: 写 bot run：收消息、显示进度、回复
part: 3
depends_on: [ch03, ch04]
status: done
touches:
  - templates/profiles/wecom-bot/internal/module/bot/run.go
  - templates/profiles/wecom-bot/internal/module/bot/run_test.go
verify:
  - 'test -z "$(gofmt -l templates/profiles/wecom-bot)"'
  - 'go vet ./templates/profiles/wecom-bot/...'
  - 'go test -race -count=1 ./templates/profiles/wecom-bot/...'
  - 'go test -count=1 ./templates/'
---

## 目标

`go run ./cmd/app bot run` 连上企业微信后一直运行，在单聊和群里回答问题，答的过程中能看到已用时间。

## 背景

- 只写 `templates/profiles/wecom-bot/internal/module/bot/run.go` 和它的测试。问答规则、排队、给用户的文字都在同一个包的 `bot.go`、`texts.go`（第 4 章写好），直接用。
- 收发消息用 `internal/infra/iwecom`（第 3 章写好）：`Run(ctx, handle)` 收消息，每条在自己的 goroutine 里调用 `handle`；`ReplyStream(ctx, reqID, streamID, content, finish)` 回复，同一个 `streamID` 再发就是用全文刷新。错误有 `ErrKicked`、`ErrDisconnected`、`*APIError`。
- 测试用的假服务是 `internal/infra/iwecom/iwecomtest`。
- 框架不给模块的命令处理中断信号，要自己做，写法照 `app/cmd_queue.go` 的 `consumerRunCommand`。
- 企业微信的限制：从第一次回复开始 10 分钟内要发 `finish: true`；一个会话每分钟最多 30 条；一条内容最长 20480 字节。
- 代码注释用中文，日志和错误信息用英文。

## 步骤

- [x] 5.1 启动：BotID 或 Secret 是空的就报错，提示填 `.env`；再执行 `Check`，CLI 没装时在连企业微信之前就报错。用 `signal.NotifyContext` 处理 `SIGINT` 和 `SIGTERM`，第二次信号直接退出。
- [x] 5.2 收到消息后先判断：
  - `MsgID` 最近 10 分钟内见过的不再处理。
  - 类型不是 `text`、`voice` 的，回复“目前只支持文字”。
  - 群里的消息去掉开头的 `@机器人名` 和后面的空白。去掉后是空的，回复“问题是空的”。
  - 历史的键：单聊是用户 ID，群里是群 ID 加用户 ID。
- [x] 5.3 进度和回答：
  - 马上回一条“正在思考”，要排队时换成“排队中”。
  - 每 5 秒刷新一次已用时间，刷新失败只写日志。
  - 答完用同一个 `streamID` 发完整回答，`finish` 是 true。出错时发对应的文字，真正的原因写进日志。
  - 回答超过 20480 字节时，在完整的字符处截断，加上“后面省略了”，加完仍不超过 20480 字节。
- [x] 5.4 发最后的回答时正好断线：每 3 秒再试一次，直到从第一次回复算起满 9 分 30 秒，还不行就写错误日志。别的错误不重试。
- [x] 5.5 退出：
  - 收到信号：取消正在执行的 CLI，给还没答完的人回一条“机器人正在重启，请重新提问”，再退出。
  - `ErrKicked`：写一条警告日志，说明有别的进程用同一个机器人连上了，命令正常结束，退出码是 0。
  - 日志只记消息 ID、用户 ID、会话类型、耗时和结果，不记问题和回答的内容。
- [x] 5.6 测试：连假服务，CLI 用假的，刷新和重试的间隔做成可以改小的字段。覆盖：
  - 单聊和群聊各一问一答，群里的 `@机器人名` 去掉了，两个人在同一个群里的历史分开；
  - 进度刷新和最后的回答用的是同一个 `streamID`，最后一条 `finish` 是 true，之后不再有刷新；
  - 图片消息、空问题、重复的 `MsgID`；
  - CLI 失败时，用户收到的文字里没有 CLI 的输出；
  - 超长的回答截断后不超过 20480 字节，而且是合法的 UTF-8；
  - 答完时断线，重连后能发出去；
  - 被踢掉时返回 nil；收到信号时没答完的人收到提示；
  - 没填 BotID 时报错，不会去连接；
  - 日志里没有问题、回答和 Secret。

## 不要做

- 不改 `iwecom`、`iagent` 和同一个包的其他文件。发现它们不够用时，在这个文件的末尾写明缺什么，停下来告诉用户。
- 不做欢迎语、主动推送、用户白名单、逐字输出。

## 怎么算做完

- 整个 profile 的测试带 `-race` 通过，不访问外网，不需要 agent CLI。
- `./templates/`：文件组织和对照名单没有被破坏。
