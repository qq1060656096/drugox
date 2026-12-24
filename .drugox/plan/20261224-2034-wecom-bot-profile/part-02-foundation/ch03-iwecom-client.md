---
id: ch03
title: 写 iwecom：企业微信长连接客户端
part: 2
depends_on: [ch01]
status: done
touches:
  - templates/profiles/wecom-bot/internal/infra/iwecom/**
  - go.mod
  - go.sum
verify:
  - 'test -z "$(gofmt -l templates/profiles/wecom-bot)"'
  - 'go vet ./templates/profiles/wecom-bot/...'
  - 'go mod verify'
  - 'go test -race -count=1 ./templates/profiles/wecom-bot/internal/infra/iwecom/...'
  - 'go test -count=1 ./templates/'
---

## 目标

能连上企业微信的长连接，收到用户的消息，把回答发回去。断网会自己重连，被新连接踢掉时退出。另有一个测试用的假服务，这一章和第 5 章都用它。

## 背景

- 包在 `templates/profiles/wecom-bot/internal/infra/iwecom`，类型和函数签名第 1 章已经建好，照着填，不改签名。
- 官方没有 Go 的 SDK，所以自己写一个小的。协议以官方文档为准：[智能机器人长连接](https://developer.work.weixin.qq.com/document/path/101463)、[接收消息](https://developer.work.weixin.qq.com/document/path/100719)。
- WebSocket 库用 `github.com/coder/websocket`（1.8.17，ISC 许可证，没有别的依赖）。它默认只收 32 KiB 以内的消息，要用 `SetReadLimit` 调到 1 MiB。
- 代码注释用中文，错误信息用英文、小写开头、带 `iwecom: ` 前缀，导出的标识符都要有注释。

### 协议

每一帧都是 JSON。`headers.req_id` 用来对应请求和回执，回执里没有 `cmd`，只有 `headers`、`errcode`、`errmsg`。

| 帧 | 方向 | 内容 |
|---|---|---|
| `aibot_subscribe` | 发 | `body: {bot_id, secret}`，连上后第一帧；`req_id` 自己生成 |
| `ping` | 发 | 没有 `body`，每 30 秒一次 |
| `aibot_msg_callback` | 收 | 用户的消息，见下 |
| `aibot_event_callback` | 收 | 事件，`body.event.eventtype` 是 `disconnected_event` 时表示被新连接踢掉 |
| `aibot_respond_msg` | 发 | 回复，`req_id` 用收到的那条消息的 |

用户的消息：

```json
{"cmd":"aibot_msg_callback","headers":{"req_id":"R"},
 "body":{"msgid":"M","aibotid":"B","chatid":"C","chattype":"group","from":{"userid":"U"},
         "msgtype":"text","text":{"content":"@机器人 最多借几本"}}}
```

单聊没有 `chatid`，`chattype` 是 `single`。语音是 `"msgtype":"voice","voice":{"content":"转好的文字"}`。其他类型有 `image`、`mixed`、`file`、`video`。

流式回复，同一个 `stream.id` 再发就是刷新，`content` 每次都是全文：

```json
{"cmd":"aibot_respond_msg","headers":{"req_id":"R"},
 "body":{"msgtype":"stream","stream":{"id":"S","finish":false,"content":"正在思考…"}}}
```

限制：一个机器人只能有一条连接，新的会踢掉旧的；订阅太频繁会被限制；从第一次发送开始 10 分钟内要发 `finish: true`；一个会话每分钟最多 30 条、每小时 1000 条；`content` 最长 20480 字节。

## 步骤

- [x] 3.1 `go get github.com/coder/websocket@v1.8.17`，写完代码后 `go mod tidy`。只应该多出这一个依赖。
- [x] 3.2 `Run`：连接、订阅、循环收帧。每条用户消息在自己的 goroutine 里调用 `handle`，不能占住收帧的循环：回执也要靠它收。`Text` 只在 `text`、`voice` 时有值，`Type` 是原始的 `msgtype`。认不出的帧和别的事件只写 debug 日志。日志里不写消息内容，不写 Secret。
- [x] 3.3 发请求、等回执：写出去后等同一个 `req_id` 的回执，最多 10 秒。`errcode` 不是 0 时返回 `*APIError`。同一条消息的几次回复用的是同一个 `req_id`，要排队一次一个，不然回执对不上。没连上时 `ReplyStream` 返回包装 `ErrDisconnected` 的错误，由调用方决定要不要再试。
- [x] 3.4 心跳每 30 秒一次，连续两次没有回执就当断线。断线后重连，间隔从 1 秒翻倍到 30 秒，加一点随机，订阅成功后重新从 1 秒算。第一次订阅就失败时 `Run` 直接返回错误，带上错误码；之后重连时的订阅失败写错误日志再重试。
- [x] 3.5 退出：
  - 收到 `disconnected_event`，`Run` 返回 `ErrKicked`，不重连，并取消正在处理的消息。
  - `ctx` 取消时不再接新消息，连接先留着，让正在处理的 `handle` 有机会发最后一次回复，最多等 10 秒，再正常关闭连接，返回 nil。
- [x] 3.6 假服务 `iwecomtest`（`internal/infra/iwecom/iwecomtest`）：用 `httptest` 起一个 WebSocket 服务，给出地址；能发用户消息、断开连接、踢掉连接、拒绝订阅、不回心跳，并记下收到的每一帧。新连接订阅成功时自动踢掉旧的，和真的一样。
- [x] 3.7 测试：把心跳间隔、重连间隔做成包内可改的字段，让测试跑得快。覆盖：
  - 订阅的帧正确；拒绝订阅时返回错误码；
  - 单聊、群聊、语音、图片各一条，字段都对；
  - 流式回复的两次刷新用同一个 `req_id` 和 `stream.id`；`errcode` 不是 0；等不到回执；
  - 断线重连后还能收到消息；没有心跳回执也会重连；
  - 被踢掉后不再连接；
  - `ctx` 取消后，处理中的消息还能发出最后一次回复；
  - 大于 32 KiB 的帧能收到。

## 不要做

- 不做欢迎语、卡片、主动推送、上传和下载文件。
- 不做回调 URL 方式和消息加解密。
- 不用社区的 SDK。
- 不连真的企业微信，那是第 8 章的事。

## 怎么算做完

- 测试带 `-race` 通过，全部连假服务，不访问外网。
- `go mod verify` 通过，`go.mod` 只多了一个直接依赖。
- `./templates/`：文件组织和对照名单没有被破坏。
