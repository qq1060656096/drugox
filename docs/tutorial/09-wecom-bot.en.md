# Chapter 9 A WeCom bot: answering questions with an agent CLI on your machine

[简体中文](09-wecom-bot.md) | English

Readers keep asking the same questions in the group chat: how many books can I borrow, are you open on Mondays. The answers are all in the documents, but nobody looks them up. This chapter builds a WeCom (WeChat Work) bot: it puts each question in a queue, and a consumer runs an agent CLI on your machine, such as Codex, lets it find the answer in a directory of documents, and sends the answer back. The profile is `wecom-bot`.

This chapter does not continue the previous ones, so you can read it on its own. If message queues are new to you, read [chapter 3](03-queue.en.md) first.

## Goal

- Get an answer in the terminal, without WeCom.
- Connect the bot to WeCom and have it answer in single and group chats.
- Know why questions go through a queue, why only one `bot run` can run, and why the CLI runs as another user in production.

## Prerequisites

- The `drugox` command and the C compiler from chapter 1; no Docker or other services.
- [Codex](https://developers.openai.com/codex/cli), installed and logged in. Another agent CLI works too.
- macOS or Linux; Windows is not supported.
- For step 3 you must be able to create a WeCom bot. If you cannot yet, skip it; the other steps work without it.

## Steps

1. Generate the project and ask a question in the terminal:

   ```bash
   drugox new mybot --profile wecom-bot --mod-path example.com/mybot
   cd mybot
   cp .env.example .env
   make init
   go run ./cmd/app bot ask "How many books can I borrow?"
   ```

   After tens of seconds it prints the answer: 5. Codex found it in `knowledge/library.md`; the wording differs each time. Then ask the other two questions in "Ask in the terminal" of the generated project's `README.en.md`.

2. Read the code: running the CLI. `AskQuestion` in `internal/module/bot/service/bot.go` joins `bot.instructions` and the question into a prompt and passes it to `internal/infra/iagent`: the prompt goes to the standard input of the CLI, and its standard output is the answer. No code knows that it runs Codex; the command and its arguments are in `bot.agent.command` in the configuration.

   To see what the CLI receives, set `bot.agent.command` to `[cat]` for a moment and ask again: it prints the prompt unchanged. Then change it back.

3. Connect to WeCom. Follow "Connect to WeCom" in the generated project's `README.en.md`: create the bot, fill in `.env`, run only `bot run` and see the question stay in the queue, then run `make consumer` and get the answer.

   Create a new bot for this, not one that is in use: according to the official documents a bot has either a long connection or a callback URL, and switching to the long connection turns the callback URL off.

4. Read the code: the way of a question.

   ```text
   bot run         entry/cmd.go       receives a message, acknowledges after enqueueing
                   → SubmitQuestions in service   sends it to topic bot.question, keyed by chat
   make consumer   entry/consumer.go  takes the question
                   → HandleQuestion in service    runs the CLI, sends the answer to the response_url
   ```

   When messages arrive together, `bot run` sends up to 32 at a time without waiting to fill a batch. It acknowledges each question only after the queue confirms the write.

   **Why a queue**: one run of the CLI takes tens of seconds. If it ran where the messages come in, the next messages would have to wait, and a restart would lose the question. With a queue `bot run` only receives, restarting the consumer loses no question, and you can run more consumers when it is busy. You need no code to limit how many CLIs run at the same time: a partition handles one message at a time, and `bot.question` starts with 8 partitions by default, so at most 8 run. Adjust this number to your machine and CLI limits before creating the topic. Existing topics do not change automatically.

   **Why a consumer can answer from another process**: every WeCom message carries a `response_url`; one POST to it sends the answer, without the long connection. It expires after 1 hour, so a question that waited longer is dropped (`ErrExpired`).

   **Why only one `bot run`**: WeCom allows one long connection per bot, and a new one kicks out the old one. Run it again in another terminal to see it: the first one prints `stopped: another process connected to wecom with the same bot` and exits. It does not reconnect, or the two would keep kicking each other out. This is also why `Boot` of the module does not connect to WeCom: `Boot` runs before every command, so one `bot ask` would kick out the running `bot run`.

5. See what a failure looks like. Set `bot.agent.command` to `["false"]` for a moment, a command that only exits with code 1; keep the quotes, because `false` without them is a boolean in YAML. Restart `make consumer` and ask again:

   | Where | What you see |
   | --- | --- |
   | the terminal of `bot ask` | `iagent: run false: exit status 1` |
   | WeCom | "Unable to answer right now, please try again later" |
   | the consumer's log | `agent failed` with the message ID and `exit status 1` |

   The output of the CLI goes neither to the user nor to the log: it may contain internal details such as file paths and accounts, and Codex repeats the question and the answer on standard error. Then change it back.

6. Use your own documents and CLI. Follow "Make it yours" in the generated project's `README.en.md`. Ask some questions you know the answers to with `bot ask`, then one that the documents do not answer, to see whether it makes something up.

7. Go live. Follow "Before production" in the generated project's `README.en.md`.

   **Why the CLI runs as another user**: `--sandbox read-only` only stops Codex from writing files. It can read the project's `.env`, which holds the Secret of the bot, and someone can ask it to in a question. `bot.instructions` is only a request and does not stop that; file permissions do.

## Learn more

- **Why a long connection and not a callback URL**: a callback needs an address that is reachable from the internet, and code to check signatures and decrypt messages. With a long connection the program connects to WeCom, so it runs on a machine in your office, which suits a CLI installed on that machine.
- **Can it answer twice**: the queue delivers at least once. When a consumer exits after it answered but before it committed its position, the question is handled again. A `response_url` works only once, so WeCom returns an error the second time; `entry/consumer.go` turns it into `mqueue.Permanent`, and the message is dropped.
- **What it does not do**: it does not remember earlier questions, show the answer word by word, limit who can ask, or handle images and files. Add what you need in `internal/module/bot`.

## Related concepts

- [mqueue: duplicates and idempotency](../../mqueue/README.md#重复和幂等) (in Chinese): why a message can be handled twice.
- [Architecture: the kernel and modules](../architecture.md#应用内核和模块) (in Chinese): when `Boot`, `Commands` and `Consumers` are called.
- [app: module commands](../../app/README.md#模块命令) (in Chinese): how a module adds its own commands.

Previous: [Chapter 8 Connecting a legacy system: consuming an existing Kafka](08-existing-kafka.en.md) · Next: [Chapter 10 From a small project to a big one](../grow/README.en.md)
