---
id: ch02
title: 写 iagent：执行 agent CLI
part: 2
depends_on: [ch01]
status: done
touches:
  - templates/profiles/wecom-bot/internal/infra/iagent/**
verify:
  - 'test -z "$(gofmt -l templates/profiles/wecom-bot)"'
  - 'go vet ./templates/profiles/wecom-bot/...'
  - 'go test -race -count=1 ./templates/profiles/wecom-bot/internal/infra/iagent/'
  - 'go test -count=1 ./templates/'
---

## 目标

给一段提示，执行配置里的命令，拿回它的回答。超时、出错、没有输出都有明确的错误，不会把出错信息当成回答。

## 背景

- 包在 `templates/profiles/wecom-bot/internal/infra/iagent`，类型和函数签名第 1 章已经建好，照着填，不改签名。
- 约定只有一条：提示从标准输入传进去，标准输出就是回答。`codex exec … -` 和 `claude -p …` 都符合。
- 实测过的两件事：
  - Codex 的过程、提示和耗费都打在标准错误，标准错误里还会重复一遍问题和回答。
  - Claude Code 登录失败时，错误打在**标准输出**，退出码是 1。所以退出码不是 0 时，标准输出不能当回答。
- Codex 装在 npm 里，是一个 Node 脚本再启动真正的程序，它收到 `SIGTERM` 会转给子进程。所以要先发 `SIGTERM`，直接 `Kill` 会留下真正的程序。
- 正式使用时命令会写成 `sudo -u <账号> timeout 290 codex …`。普通账号一般没有权限结束 `sudo` 启动的进程，这种命令靠自己带的 `timeout` 结束。
- `.env` 里的值由 `mconfig` 自己读，不会放进进程的环境变量。但部署时密钥可能是用环境变量传给应用的，这时不能再传给 CLI。
- 代码注释用中文，错误信息用英文、小写开头、带 `iagent: ` 前缀，导出的标识符都要有注释。

## 步骤

- [x] 2.1 `New` 校验：命令不能为空，`Timeout` 大于 0，`Dir` 是存在的目录。命令写成相对路径（如 `./agent.sh`）时按启动时的目录换成绝对路径，不然会按 `Dir` 去找。`Check` 用 `exec.LookPath` 找命令，找不到时的错误说清是哪个命令、在配置的哪一项。`Run` 用 `exec.CommandContext` 直接执行，不经过 shell，工作目录是 `Dir`，提示写进标准输入。返回去掉首尾空白的标准输出。
- [x] 2.2 超时和取消：设 `cmd.Cancel` 发 `SIGTERM`（发不出去时 `Kill`），`cmd.WaitDelay` 5 秒后强制结束。超过 `Timeout` 返回 `ErrTimeout`；调用方的 `ctx` 取消时返回 `ctx` 的错误，两种要分得开。结束不了的进程（如上面的 `sudo`）等它自己退出，在注释里写明。进程正常退出、只是管道还没关时，`Wait` 返回 `exec.ErrWaitDelay`，这时回答是完整的，按成功处理。
- [x] 2.3 出错的几种情况：退出码不是 0 返回 `*ExitError`，带退出码和标准错误的最后 2 KiB，不带标准输出的内容，只说明标准输出有多少字节；退出码是 0 但没有输出返回 `ErrEmpty`。标准输出最多收 1 MiB，多出来的丢掉，不能让子进程因为管道写满而卡住。
- [x] 2.4 子进程的环境变量是当前进程的去掉 `DropEnv` 里列出的名字。
- [x] 2.5 测试：把测试程序自己当成假 CLI（用环境变量切换行为，写法见标准库 `os/exec` 测试里的 helper process），覆盖：
  - 正常回答，中文和多行提示原样收到；以 `-` 开头的问题不会被当成参数；
  - 超时，进程真的结束了；`ctx` 取消；
  - 退出码 1 且标准输出有字，错误信息里没有这些字；
  - 没有输出；输出超过 1 MiB；
  - `DropEnv` 里的变量子进程看不到；
  - 命令不存在时 `Check` 报错；相对路径的命令能执行。

## 不要做

- 不认具体是哪个 CLI，不解析各家的事件格式，不做逐字输出。
- 不在这里拼提示、不管历史和并发，那是第 4 章的事。
- 不写只能在某个系统上编译的代码。

## 怎么算做完

- 测试带 `-race` 通过，不需要装任何 agent CLI。
- `./templates/`：文件组织和对照名单没有被破坏。
