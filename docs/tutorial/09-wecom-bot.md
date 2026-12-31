# 第 9 章 企业微信机器人：用本机的 agent CLI 回答问题

简体中文 | [English](09-wecom-bot.en.md)

读者总在群里问同样的问题：最多借几本、周一开不开门。答案都写在文档里，只是没人去翻。这一章做一个企业微信的智能机器人：收到问题后放进队列，由消费者执行本机的 agent CLI（如 Codex），让它在资料目录里找答案，再把回答发回去。对应的 profile 是 `wecom-bot`。

这一章不接着前面的章，可以单独读。没用过消息队列时，先看[第 3 章](03-queue.md)。

## 目标

- 在终端里问出一个回答，不需要企业微信。
- 把机器人接进企业微信，在单聊和群里回答问题。
- 知道为什么问题要先进队列，为什么 `bot run` 只能运行一个，为什么上线时 CLI 要换一个账号执行。

## 前提

- 第 1 章装好的 `drugox` 命令行和 C 编译器，不需要 Docker 和别的服务。
- 装好并登录过的 [Codex](https://developers.openai.com/codex/cli)，用别的 agent CLI 也可以。
- macOS 或 Linux，不支持 Windows。
- 第 3 步要能在企业微信里建智能机器人。暂时没有时跳过这一步，其他步骤照样能做。

## 步骤

1. 生成项目，在终端里问一个问题：

   ```bash
   drugox new mybot --profile wecom-bot --mod-path example.com/mybot
   cd mybot
   cp .env.example .env
   make init
   go run ./cmd/app bot ask "最多借几本书？"
   ```

   几十秒后打印回答：5 本。它是 Codex 从 `knowledge/library.md` 里找到的，每次的措辞会有些不同。再照生成项目 `README.md` 的“在终端里问”，把另外两个问题也问一遍。

2. 读代码：执行 CLI。`internal/module/bot/service/bot.go` 的 `AskQuestion` 把 `bot.instructions` 和问题拼成提示，交给 `internal/infra/iagent`：提示写进 CLI 的标准输入，标准输出就是回答。没有哪一段代码知道执行的是 Codex，命令和参数都写在配置的 `bot.agent.command` 里。

   想看 CLI 收到了什么，把 `bot.agent.command` 临时换成 `[cat]` 再问一次，它把提示原样打印出来。看完改回来。

3. 接进企业微信。照生成项目 `README.md` 的“接进企业微信”一节做：建机器人，填 `.env`，先只运行 `bot run`，看到问题留在队列里，再运行 `make consumer`，收到回答。

   新建一个机器人来试，不要用正在用的：官方文档写明，长连接和回调地址只能选一种，换成长连接以后，原来的回调地址就不再生效。

4. 读代码：一个问题怎么走。

   ```text
   bot run         entry/cmd.go       收到消息，入队后回复“收到，正在思考……”
                   → service 的 SubmitQuestions   发到 topic bot.question，key 是会话
   make consumer   entry/consumer.go  取出问题
                   → service 的 HandleQuestion    执行 CLI，把回答发到 response_url
   ```

   集中收到消息时，`bot run` 最多一次发送 32 条，不等凑满。队列确认写入后再逐条回复已收到。

   **为什么要放进队列**：执行一次 CLI 要几十秒，在收消息的地方直接执行，后面的消息就得等着；进程这时重启，问题也丢了。放进队列以后，`bot run` 只收不答，重启消费者不丢问题，忙不过来时可以多开消费者。同时最多执行几个 CLI 不用自己写代码控制：一个分区一次只处理一条，`bot.question` 新建时默认有 8 个分区，最多同时执行 8 个。建主题前按机器资源和 CLI 配额调整，已有主题不会自动变更。

   **为什么消费者能在另一个进程里回答**：企业微信的每条消息都带一个 `response_url`，往里 POST 一次就能回答，不用那条长连接。它 1 小时后失效，所以等了更久的问题直接丢弃（`ErrExpired`）。

   **为什么 `bot run` 只能运行一个**：企业微信规定一个机器人同时只有一条长连接，新的会踢掉旧的。另开一个终端再运行一次就能看到：先启动的那个打印 `stopped: another process connected to wecom with the same bot`，然后退出。它不重连，不然两个进程会一直互相踢。模块的 `Boot` 里不连企业微信也是这个原因：执行每个命令前都会 `Boot`，在那里连上的话，执行一次 `bot ask` 就会把正在运行的 `bot run` 踢掉。

5. 看看出错时是什么样。把 `bot.agent.command` 临时换成 `["false"]`，这个命令只以退出码 1 结束；引号不能省，不加引号的 `false` 在 YAML 里是布尔值。重新启动 `make consumer`，再问一次：

   | 在哪 | 看到什么 |
   | --- | --- |
   | `bot ask` 的终端 | `iagent: run false: exit status 1` |
   | 企业微信 | “暂时答不了，请稍后再试” |
   | 消费者的日志 | `agent failed`，带着消息 ID 和 `exit status 1` |

   CLI 的输出既不发给用户，也不写进日志：里面可能有文件路径、账号这类内部信息，Codex 还会在标准错误里重复问题和回答。看完改回来。

6. 换成自己的资料和 CLI。照生成项目 `README.md` 的“改成自己的”一节做，用 `bot ask` 问几个你知道答案的问题，再问一个资料里没有的，看它会不会编。

7. 上线。照生成项目 `README.md` 的“上线前”一节做。

   **为什么 CLI 要换一个账号执行**：`--sandbox read-only` 只保证 Codex 不能写文件，它读得到项目的 `.env`，里面有机器人的 Secret。提问的人可以在问题里要求它读这些文件，`bot.instructions` 只是一句要求，挡不住，能挡住的是文件的权限。

## 进一步了解

- **为什么用长连接，不用回调 URL**：回调要有公网能访问的地址，还要验签名、解密。长连接由程序主动连到企业微信，在办公室的一台机器上就能跑，适合执行本机装好的 CLI。
- **会不会回答两次**：队列至少投递一次，消费者回答完、还没提交位置就退出时，同一个问题会再处理一遍。`response_url` 只能用一次，第二次企业微信返回错误，`entry/consumer.go` 把它转成 `mqueue.Permanent`，丢弃这条消息。
- **没有做的**：不记得前面问过什么，不逐字显示回答，不限制谁能提问，不收发图片和文件。需要时在 `internal/module/bot` 里自己加。

## 相关概念

- [mqueue：重复和幂等](../../mqueue/README.md#重复和幂等)：为什么同一条消息会处理两次。
- [架构概览：应用内核和模块](../architecture.md#应用内核和模块)：`Boot`、`Commands`、`Consumers` 什么时候调用。
- [app：模块命令](../../app/README.md#模块命令)：模块怎么加自己的命令。

上一章：[第 8 章 接入老系统：消费已有的 Kafka](08-existing-kafka.md) · 下一章：[第 10 章 从小项目到大项目](../grow/README.md)
