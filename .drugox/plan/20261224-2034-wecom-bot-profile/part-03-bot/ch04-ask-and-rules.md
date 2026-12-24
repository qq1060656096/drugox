---
id: ch04
title: 写问答规则和 bot ask
part: 3
depends_on: [ch02]
status: done
touches:
  - templates/profiles/wecom-bot/internal/module/bot/module.go
  - templates/profiles/wecom-bot/internal/module/bot/bot.go
  - templates/profiles/wecom-bot/internal/module/bot/bot_test.go
  - templates/profiles/wecom-bot/internal/module/bot/texts.go
  - templates/profiles/wecom-bot/internal/module/bot/cmd.go
  - templates/profiles/wecom-bot/internal/module/bot/cmd_test.go
  - templates/profiles/wecom-bot/internal/module/bot/translations/zh-CN.toml
verify:
  - 'test -z "$(gofmt -l templates/profiles/wecom-bot)"'
  - 'go vet ./templates/profiles/wecom-bot/...'
  - 'go test -race -count=1 ./templates/profiles/wecom-bot/internal/module/bot/ ./templates/profiles/wecom-bot/cmd/app/'
  - 'go test -count=1 ./templates/'
  - 'd="$(mktemp -d)/p" && go run ./cmd/drugox new "$d" -m example.com/p --profile wecom-bot --replace "$PWD" && (cd "$d" && go run ./cmd/app lang extract && diff internal/module/bot/translations/zh-CN.toml "$OLDPWD/templates/profiles/wecom-bot/internal/module/bot/translations/zh-CN.toml" && ! grep -n "= \"\"$" internal/module/bot/translations/zh-CN.toml)'
---

## 目标

`go run ./cmd/app bot ask "最多借几本书？"` 能根据 `knowledge/` 里的文档打印回答，不需要企业微信。连续追问、排队、超时这些规则都写好并测过，第 5 章直接用。

## 背景

- 模块在 `templates/profiles/wecom-bot/internal/module/bot`，不分层，文件第 1 章已经全部建好。这一章不增加也不删除 Go 文件：`templates/layout_test.go` 的 `flatModules` 列着文件名。
- 执行 CLI 用 `internal/infra/iagent`（第 2 章写好）：`Run(ctx, prompt)` 返回回答，错误有 `ErrTimeout`、`ErrEmpty`、`*ExitError`。
- 配置段 `bot` 在 `config/config.yaml.tmpl`，这一章不改它：`knowledge_dir`、`instructions`、`agent.command`、`agent.timeout`、`max_concurrent`、`history_turns`、`wecom.url`、`wecom.bot_id`、`wecom.secret`。
- 发给用户的文字用 `mlang.T(ctx, "英文原文")` 翻译，原文必须是字符串字面量。命令里的 `cmd.Context()` 带着应用的翻译器，默认是中文。命令的帮助文字用构建命令时的 `lctx`。写法照 `templates/profiles/lite/internal/module/book/entry/cmd.go`。
- 企业微信要求从第一次回复开始 10 分钟内答完，所以排队的时间也要算进去。
- 代码注释用中文，错误信息和日志用英文，导出的标识符都要有注释。

## 步骤

- [x] 4.1 `bot.go`：`Bot` 持有配置、执行 CLI 的接口（只有 `Run`，测试时换成假的）和日志。拼提示的顺序是：配置里的 `instructions`、这个会话最近几轮的问答、这次的问题，每段前面有标题。问题按原样放进去。
- [x] 4.2 历史：
  - 键由调用方给，一个人在一个会话里是一个键。
  - 只记答成功的，最多 `history_turns` 轮，每条最多留 2000 个字符，`history_turns` 是 0 时不记。
  - 最多记 1000 个键，超过时丢掉最久没用的。
- [x] 4.3 排队：
  - 同一个键同时只答一个问题，后来的等前面的答完。
  - 全部加起来最多同时执行 `max_concurrent` 个 CLI。
  - 要等的时候调用一次调用方给的回调，让它提示“排队中”。
  - 最多等“9 分 30 秒减去 `agent.timeout`”，超过返回 `errBusy`。
  - `ctx` 取消时马上返回，不占位置。
- [x] 4.4 `texts.go`：把发给用户的文字一次写全，每段一个函数，第 5 章直接用。有：正在思考（带已用秒数）、排队中、超时了请重试、暂时答不了、现在太忙、目前只支持文字、问题是空的、回答太长后面省略了、机器人正在重启请重新提问；还有命令行用的“没填 BotID 或 Secret”。另写一个函数把错误换成给用户的文字，认不出的错误一律是“暂时答不了”，不带原因。
- [x] 4.5 组装和命令：
  - `module.go` 的 `Boot` 校验配置：`max_concurrent` 至少 1，`history_turns` 不小于 0，`agent.timeout` 大于 0 且不超过 9 分钟，错误里写明是哪一项。创建 `iagent.Runner` 时 `DropEnv` 传 `WECOM_BOT_ID`、`WECOM_BOT_SECRET`。`Boot` 不检查 CLI 装没装，也不连企业微信。
  - `bot ask <question>`：先 `Check`，再问，回答打印到标准输出，“正在思考”打印到标准错误。这个命令给开发者用，出错时把真正的原因打印出来，包括 CLI 的退出码和标准错误的最后几行。
- [x] 4.6 译文写进 `translations/zh-CN.toml`，包括 `run.go` 里第 1 章写好的帮助文字。提取的办法就是 `verify` 最后一条：生成一个临时项目，在里面执行 `lang extract`，再把结果抄回来。
- [x] 4.7 测试：
  - 提示里有要求、历史和问题，顺序对；历史只留最近几轮，换一个键看不到；失败的不进历史；
  - 同一个键的两个问题按顺序答；不同的键最多同时执行 `max_concurrent` 个；等太久返回 `errBusy`；等的时候取消；
  - 每种错误对应的文字，认不出的错误不会把原因带给用户；
  - 配置不对时 `Boot` 报错；
  - `bot ask` 成功和失败时的输出，用中文和英文各测一次。

## 不要做

- 不写收发企业微信消息的代码，不改 `run.go`、`run_test.go`，那是第 5 章的事。
- 不改 `iagent`、配置文件和对照名单。
- 不把历史写进文件或数据库。

## 怎么算做完

- 测试带 `-race` 通过，不需要装任何 agent CLI。
- `./templates/`：模块的文件没有增减。
- 最后一条：在生成的项目里提取文字，和仓库里的译文文件一样，而且没有空的译文。
