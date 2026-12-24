# 第 10 章 企业微信机器人：用本机的 agent CLI 回答问题

简体中文 | [English](10-wecom-bot.en.md)

读者总在群里问同样的问题：最多借几本、周一开不开门。答案都写在文档里，只是没人去翻。这一章做一个企业微信的智能机器人：收到问题后执行本机的 agent CLI（如 Codex），让它在资料目录里找答案，再把回答发回去。profile `wecom-bot` 就是这样一个项目，drugox 只管收发消息，怎么找资料、怎么回答都是 agent CLI 的事。

先在终端里问出一个回答，再接进企业微信，然后换成自己的资料。这一章不接着前面的章，可以单独读。

## 目标

- 在终端里问出一个回答，不需要企业微信。
- 把机器人接进企业微信，在单聊和群里回答问题。
- 换成自己的资料，换成别的 agent CLI。
- 知道三件事的原因：为什么 `bot run` 只能跑一个，为什么 CLI 出错时不把它的输出发给用户，为什么上线时 CLI 要换一个账号执行。

## 前提

- 第 1 章装好的 `drugox` 命令行。项目没有数据库，不需要 Docker 和别的服务。
- 装好并登录过的 [Codex](https://developers.openai.com/codex/cli)。用别的 agent CLI 也可以，先看第 6 步。
- macOS 或 Linux，Windows 上没有验证过。
- 第 3、4 步要能在企业微信里建智能机器人。暂时没有时跳过这两步，其他步骤照样能做。

## 步骤

1. 生成项目，在终端里问一个问题：

   ```bash
   drugox new mybot --profile wecom-bot --mod-path example.com/mybot
   cd mybot
   make ask q="最多借几本书？"
   ```

   先看到“正在思考……”，几十秒后打印回答：5 本。它是 Codex 从 `knowledge/library.md` 里找到的，每次的措辞会有些不同。

   再照生成项目 `README.md` 里“示例”一节的“在终端里问”，把另外两个问题也问一遍。第三个问题在文档里没有答案，应该回答不知道，这是 `config/config.yaml` 的 `bot.instructions` 要求的。

   没有回答时，终端里会打印真正的原因，如没装 Codex、没有登录。先把这一步走通，再往下做。

2. 读代码：一个问题怎么走。

   ```text
   bot ask、bot run
     → internal/module/bot/bot.go 的 Ask    排队，拼出提示：要求、最近几轮问答、这次的问题
     → internal/infra/iagent 的 Run          在 knowledge/ 里执行 CLI：提示写进标准输入，标准输出就是回答
   ```

   项目里没有哪一段代码知道执行的是 Codex：命令和参数都写在 `bot.agent.command`，对 CLI 的约定只有“问题从标准输入进去，标准输出就是回答”。

   想看 CLI 到底收到了什么，把 `bot.agent.command` 临时换成 `[cat]`，再问一次“周一开门吗？”，它把收到的提示原样打印出来：

   ```text
   # Instructions

   你是图书馆的问答助手，回答读者的问题。
   ...

   # Question

   周一开门吗？
   ```

   看完改回来。

3. 在企业微信里建一个智能机器人，开启 API 模式，接收消息的方式选长连接，拿到两个值：BotID 说明是哪个机器人，Secret 是长连接专用的密钥。在哪个页面、点什么，以官方文档为准：[智能机器人概述](https://developer.work.weixin.qq.com/document/path/101039)、[长连接](https://developer.work.weixin.qq.com/document/path/101463)。

   - 机器人的名字里不要有空格，第 4 步会说为什么。
   - 新建一个来试，不要用正在用的机器人：官方文档写明，长连接和回调地址只能选一种，换成长连接以后，原来的回调地址就不再生效。

4. 照生成项目 `README.md` 的“接进企业微信”一节，把两个值填进 `.env`，执行 `make run`，在单聊和群里各问一次。留意这几处：
   - 机器人马上回复“正在思考……”，每隔几秒刷新已用的时间，答完后同一条消息换成完整的回答；
   - 问完“周一开门吗？”接着问“那周日呢？”，它知道问的还是开门时间：每个人在每个会话里记最近 5 轮；
   - 在群里要 @ 机器人。消息里带着 `@机器人名`，项目去掉它，但是不知道机器人叫什么，只能去到第一个空白。名字里有空格时，后半截会留在问题里；
   - 三个人一起问，第三个人看到“排队中，轮到了就回答”：默认最多同时执行 2 个 CLI；
   - 还没答完时按 Ctrl+C，提问的人收到“机器人正在重启，请重新提问”。

   **为什么 `bot run` 只能跑一个**：企业微信规定一个机器人同时只有一条长连接，新的连接会踢掉旧的。另开一个终端再执行一次 `make run` 就能看到：先启动的那个打印 `stopped: another process connected to wecom with the same bot`，然后退出。它不重连，不然两个进程会一直互相踢。所以多开几个不能分担压力，嫌慢时把 `bot.max_concurrent` 调大；开发和调试另外建一个机器人。

   `Boot` 里不连企业微信也是这个原因：框架执行模块的每个命令前都会 `Boot`，在那里连上的话，执行一次 `bot ask` 就会把正在运行的 `bot run` 踢掉。

5. 换成自己的资料：
   - 把 `knowledge/` 里的两个文件换成自己的，再把 `config/config.yaml` 里 `bot.instructions` 的第一句改成自己的场景。留下“只根据当前目录里的文件回答”“文件里没有依据时，直接说不知道”这两句，不然它会用自己的知识补充。
   - 用 `make ask` 问几个你知道答案的问题，再问一个资料里没有的，看它会不会编。
   - 重新启动 `make run`。以后只改资料不用重启，CLI 每次回答时都重新读。

   能给机器人发消息的人，都能问出 `knowledge/` 里的内容，所以只放可以公开给他们的资料。

6. 换成别的 CLI，看看出错时是什么样。CLI 要满足什么条件，见生成项目 `README.md` 的“换 agent CLI”一节；`config/config.yaml` 的注释里有 Claude Code 的写法，还没有验证过正常回答，没通时看同一节。换了以后先用 `make ask` 问一次，通了再启动 `make run`。

   再把 `bot.agent.command` 临时换成 `["false"]`，这个命令什么都不输出，只以退出码 1 结束。引号不能省：不加引号的 `false` 在 YAML 里是布尔值，不是命令的名字。同一个错误，两处看到的不一样：

   | 在哪 | 看到什么 |
   | --- | --- |
   | `make ask` 的终端 | `iagent: exit code 1, 0 bytes on stdout` |
   | 企业微信 | “暂时答不了，请稍后再试” |
   | `bot run` 的日志 | `message handled`，`result=failed exit_code=1 stdout_bytes=0` |

   **为什么不把 CLI 的输出发给用户**：出错时的输出是给开发者看的，里面可能有文件路径、账号这类内部信息，发出去就收不回来了，用户看了也没有用。有的 CLI 还把错误打在标准输出：Claude Code 登录失败时就是这样。所以项目先看退出码，不是 0 就不当成回答。

   日志里也没有 CLI 的输出，因为 Codex 会在标准错误里重复问题和回答，记下来就等于记了大家问过什么。要看完整的原因，在终端里用 `make ask` 问一次。

   看完改回来。

7. 上线。照生成项目 `README.md` 的“上线前”一节做：CLI 换一个账号执行，只运行一个 `bot run`，用 systemd 管理。

   **为什么 CLI 要换账号执行**：`--sandbox read-only` 只保证 Codex 不能写文件，读没有限制在 `knowledge/` 里，它读得到项目的 `.env`，里面有机器人的 Secret。提问的人可以在问题里要求它读这些文件，`bot.instructions` 只是一句要求，挡不住。能挡住的是文件的权限：

   | CLI 用哪个账号 | 读得到 `.env` 吗 |
   | --- | --- |
   | 和机器人同一个账号，哪怕是专门为它建的 | 读得到：机器人自己要读 `.env` |
   | 另一个账号，`.env` 只让机器人的账号读 | 读不到 |

   换账号只改配置，在命令前面加上 `sudo -u botagent timeout 290`。其中的 `timeout` 不能省：CLI 换了账号，机器人就没有权限结束它。不带 `timeout` 时，卡住的 CLI 会一直占着 `max_concurrent` 的一个位置，默认只有两个，都占住以后谁的问题都答不了。290 秒比 `bot.agent.timeout` 的 5 分钟短，让它自己先到时间结束，用户收到的是“超时了，请重试”。

   systemd 用 `Restart=on-failure`，不用 `always`。被新连接踢掉时，`bot run` 以 0 退出，表示别的进程接手了，这时再拉起来就会互相踢；第一次就连不上时退出码不是 0，会再启动。

## 进一步了解

- **为什么用长连接，不用回调 URL**：回调要有公网能访问的地址，还要验签名、解密。长连接由程序主动连到企业微信，在办公室的一台机器上就能跑，适合执行本机装好的 CLI。
- **要等多久**：一次回答一般几十秒。企业微信要求 10 分钟内答完，排队也算在内，所以 `bot.agent.timeout` 最多设 9 分钟，排队太久时回复“现在太忙了，请稍后再试”，见生成项目 `README.md` 的“回答的规则”。
- **断线**：连上以后再断线会自己重连，正在答的问题不受影响；最后的回答没有发到时，重连后再发。
- **没有做的**：不限制谁能提问，不逐字显示回答，不主动发消息，不收发图片和文件，不把聊天记录存下来。需要时在 `internal/module/bot` 里自己加，每个文件管什么见项目的 `AGENTS.md`。
- **没有的命令**：项目没有 HTTP 服务，`cmd/app/main.go` 的 `BuiltinCommands` 只挂了五个自带命令，所以没有 `serve`、`migrate`。以后加了 HTTP 接口或后台任务，在那里加上 `serve` 或 `job`，见 [app：只挂需要的自带命令](../../app/README.md#只挂需要的自带命令)。
- **怎么测**：`make test` 不需要企业微信和 agent CLI：测试程序自己扮演 CLI，`internal/infra/iwecom/iwecomtest` 在本机起一个假的企业微信。

## 相关概念

- [架构概览：应用内核和模块](../architecture.md#应用内核和模块)：`Boot`、`Commands` 什么时候调用。
- [app：模块命令](../../app/README.md#模块命令)：模块怎么加自己的命令，帮助和提示语用什么语言。
- [drugox 命令行：创建项目](../../cmd/drugox/README.md#创建项目)：`wecom-bot` 和别的 profile 有哪些不同。

上一章：[第 9 章 SaaS 起点：注册、登录和多个业务库](09-saas.md)
