# Chapter 10 A WeCom bot: answering questions with an agent CLI on your machine

[简体中文](10-wecom-bot.md) | English

Readers keep asking the same questions in the group chat: how many books can I borrow, are you open on Mondays. The answers are all in the documents, but nobody looks them up. This chapter builds a WeCom (WeChat Work) bot: when a question comes in, it runs an agent CLI on your machine, such as Codex, lets it find the answer in a directory of documents, and sends the answer back. The `wecom-bot` profile is such a project: drugox only receives and sends the messages, while finding the facts and writing the answer is up to the agent CLI.

First you get an answer in the terminal, then you connect the bot to WeCom, and then you switch to your own documents. This chapter does not continue the previous ones, so you can read it on its own.

## Goal

- Get an answer in the terminal, without WeCom.
- Connect the bot to WeCom and have it answer in single and group chats.
- Switch to your own documents and to another agent CLI.
- Know the reasons for three things: why only one `bot run` can run, why the output of the CLI is not sent to the user when it fails, and why the CLI runs as another user when you go live.

## Prerequisites

- The `drugox` command installed in chapter 1. The project has no database and needs neither Docker nor any other service.
- [Codex](https://developers.openai.com/codex/cli), installed and logged in. Another agent CLI works too; read step 6 first.
- macOS or Linux; it has not been tried on Windows.
- For steps 3 and 4 you must be able to create a WeCom bot. If you cannot yet, skip these two; the other steps work without them.

## Steps

1. Generate the project and ask a question in the terminal:

   ```bash
   drugox new mybot --profile wecom-bot --mod-path example.com/mybot
   cd mybot
   make ask q="How many books can I borrow?"
   ```

   You first see "正在思考……" (thinking), and some tens of seconds later the answer: 5 books. Codex found it in `knowledge/library.md`; the example documents are in Chinese, and the wording of the answer differs a little every time.

   Then ask the other two questions from "Ask in the terminal" in the "Example" section of the generated project's `README.en.md`. The answer to the third one is not in the documents, so it should say it does not know; `bot.instructions` in `config/config.yaml` asks for that.

   When there is no answer, the terminal shows the real reason, for example that Codex is not installed or not logged in. Get this step working before you go on.

2. Read the code: the way of a question.

   ```text
   bot ask, bot run
     → Ask in internal/module/bot/bot.go    wait in the queue, build the prompt: instructions, recent turns, this question
     → Run in internal/infra/iagent         run the CLI in knowledge/: the prompt goes to stdin, stdout is the answer
   ```

   No code in the project knows that it is running Codex: the command and its arguments are in `bot.agent.command`, and all that is asked of the CLI is "the question comes in on standard input, and standard output is the answer".

   To see what the CLI really gets, change `bot.agent.command` to `[cat]` for a moment and ask "Are you open on Mondays?". It prints the prompt just as it received it, with the default instructions in Chinese:

   ```text
   # Instructions

   你是图书馆的问答助手，回答读者的问题。
   ...

   # Question

   Are you open on Mondays?
   ```

   Change it back when you are done.

3. Create a bot in WeCom, turn on its API mode, choose the WebSocket connection (长连接) for receiving messages, and get two values: the BotID says which bot it is, and the secret is the key for this kind of connection only. For the pages to open and what to click, go by the official documents, in Chinese: [overview of WeCom bots](https://developer.work.weixin.qq.com/document/path/101039) and [WebSocket connection](https://developer.work.weixin.qq.com/document/path/101463).

   - Give the bot a name without spaces; step 4 says why.
   - Create a new bot for this instead of using one that is in use: according to the official documents, a bot uses either the connection or a callback URL, and after switching to the connection its old callback URL no longer works.

4. Follow "Connect it to WeCom" in the generated project's `README.en.md`: put the two values into `.env`, run `make run`, and ask once in a single chat and once in a group. Watch for these:
   - the bot replies "正在思考……" at once, refreshes the elapsed time every few seconds, and replaces the same message with the complete answer when it is done;
   - after "Are you open on Mondays?", ask "And on Sundays?": it knows you still mean the opening hours, because it remembers the last 5 turns per person and chat;
   - in a group you have to @ the bot. The message then contains `@bot-name`, which the project removes; it does not know the name of the bot, though, so it can only remove everything up to the first whitespace. With a space in the name, the second half stays in the question;
   - when three people ask at the same time, the third one sees "排队中，轮到了就回答" (in the queue): by default at most 2 CLIs run at the same time;
   - press Ctrl+C while a question is being answered, and the person who asked gets "机器人正在重启，请重新提问" (the bot is restarting, please ask again).

   **Why only one `bot run` can run**: WeCom allows a bot only one connection at a time, and a new one kicks out the old one. Run `make run` again in another terminal to see it: the one started first prints `stopped: another process connected to wecom with the same bot` and exits. It does not reconnect, otherwise the two processes would keep kicking each other out. So starting several of them does not share the load; when it is too slow, raise `bot.max_concurrent`. For development and debugging, create another bot.

   This is also why `Boot` does not connect to WeCom: the framework runs `Boot` before every command of a module, so if it connected there, a single `bot ask` would kick out the running `bot run`.

5. Switch to your own documents:
   - Replace the two files in `knowledge/` with your own, and change the first sentence of `bot.instructions` in `config/config.yaml` to fit. Keep the two sentences "只根据当前目录里的文件回答" (answer only from the files in the current directory) and "文件里没有依据时，直接说不知道" (say you do not know when the files do not tell), or put the same in your own language; otherwise it fills in from its own knowledge.
   - With `make ask`, ask a few questions you know the answers to, then one that is not in the documents, and see whether it makes something up.
   - Restart `make run`. Later changes to the documents need no restart: the CLI reads them again for every question.

   Whoever can send messages to the bot can get the content of `knowledge/` out, so put only documents there that these people may see.

6. Switch to another CLI, and see what a failure looks like. What the CLI must do is in "Use another agent CLI" in the generated project's `README.en.md`; a comment in `config/config.yaml` has the command for Claude Code. A normal answer with it has not been verified yet; when it does not work, see the same section. After switching, ask one question with `make ask` first, and start `make run` only when that works.

   Then change `bot.agent.command` to `["false"]` for a moment: this command prints nothing and exits with code 1. Keep the quotes: without them, `false` is a boolean in YAML, not the name of a command. The same failure looks different in different places:

   | Where | What you see |
   | --- | --- |
   | the terminal with `make ask` | `iagent: exit code 1, 0 bytes on stdout` |
   | WeCom | "暂时答不了，请稍后再试" (unable to answer right now, please try again later) |
   | the log of `bot run` | `message handled` with `result=failed exit_code=1 stdout_bytes=0` |

   **Why the output of the CLI is not sent to the user**: what it prints on failure is for developers and may contain internal details such as file paths and accounts. Once sent it cannot be taken back, and it is of no use to the user anyway. Some CLIs even print their errors to standard output, as Claude Code does when it is not logged in. So the project looks at the exit code first and does not take the output as an answer unless the code is 0.

   The log does not have the output of the CLI either: Codex repeats the question and the answer on standard error, so logging it would record what everyone asked. To see the full reason, ask once in the terminal with `make ask`.

   Change it back when you are done.

7. Go live. Follow "Before you go live" in the generated project's `README.en.md`: run the CLI as another user, run only one `bot run`, and manage it with systemd.

   **Why the CLI runs as another user**: `--sandbox read-only` only keeps Codex from writing files. Reading is not limited to `knowledge/`, so it can read the project's `.env` with the secret of the bot. Someone can ask it in a question to read these files, and `bot.instructions` is only a request that does not stop it. What does stop it are the file permissions:

   | Which user runs the CLI | Can it read `.env`? |
   | --- | --- |
   | the same one as the bot, even one created just for it | yes: the bot itself has to read `.env` |
   | another one, with `.env` readable only by the bot's user | no |

   Running it as another user only takes a change in the configuration: put `sudo -u botagent timeout -k 5 290` in front of the command. It tells the CLI to exit after 290 seconds, and kills it when it is still there 5 seconds later. Do not leave this part out: once the CLI runs as another user, the bot is not allowed to end it. It can only end `sudo`, and CLIs that hang stay in the background and pile up. 290 seconds is shorter than the 5 minutes of `bot.agent.timeout`, so the CLI is ended by its own `timeout` first, and the user gets "超时了，请重试" (timed out, please try again).

   With systemd, use `Restart=on-failure`, not `always`. When a new connection kicks it out, `bot run` exits with 0, which means another process has taken over, and starting it again would make the two kick each other out; when the first connection fails, the exit code is not 0 and it is started again.

## Expand your understanding

- **Why a WebSocket connection and not a callback URL**: a callback needs an address that can be reached from the internet, and code that verifies signatures and decrypts messages. With the connection, the program connects to WeCom itself, so it runs on any machine in the office, which suits running a CLI installed on that machine.
- **How long an answer takes**: usually some tens of seconds. WeCom requires the answer within 10 minutes, including the time in the queue, so `bot.agent.timeout` is at most 9 minutes, and a question that waits too long gets "现在太忙了，请稍后再试" (too busy right now, please try again later). See "How it answers" in the generated project's `README.en.md`.
- **Lost connections**: once it has been connected, it reconnects by itself, and questions in progress go on; a final answer that did not get through is sent again after reconnecting.
- **What it does not do**: it does not limit who may ask, show the answer word by word, send messages on its own, handle images and files, or store the conversations. Add what you need in `internal/module/bot`; the project's `AGENTS.md` (in Chinese) says what each file is for.
- **Commands it does not have**: the project has no HTTP server, and `BuiltinCommands` in `cmd/app/main.go` lists only five built-in commands, so there is no `serve` and no `migrate`. When you add an HTTP API or background jobs later, add `serve` or `job` there; see [app: only the built-in commands you need](../../app/README.md#只挂需要的自带命令) (in Chinese).
- **How it is tested**: `make test` needs neither WeCom nor an agent CLI: the test program plays the CLI itself, and `internal/infra/iwecom/iwecomtest` starts a fake WeCom on your machine.

## Related concepts

- [Architecture: the kernel and modules](../architecture.md#应用内核和模块) (in Chinese): when `Boot` and `Commands` are called.
- [app: module commands](../../app/README.md#模块命令) (in Chinese): how a module adds its own commands, and the language of their help and messages.
- [drugox CLI: create a project](../../cmd/drugox/README.md#创建项目) (in Chinese): how `wecom-bot` differs from the other profiles.

Previous: [Chapter 9 A SaaS starter: sign-up, login and several business databases](09-saas.en.md)
