# 第 1 章 安装并运行图书馆

简体中文 | [English](01-run.en.md)

这一章装好 drugox 命令行，生成图书馆项目（profile `lite`），用命令行登记一本书，再通过 HTTP 查到它。

## 目标

- 装好 `drugox` 命令行。
- 生成一个能运行的项目，知道它由哪几部分组成。
- 用命令行和 HTTP 各调用一次图书模块。

## 前提

- Go 1.27 或更高版本，用 `go version` 查看。
- C 编译器：SQLite 驱动用 cgo。macOS 运行 `xcode-select --install`，Debian、Ubuntu 装 `gcc`。
- 不需要数据库、Redis 或 Docker：profile `lite` 用 SQLite，数据存在项目的 `runtime/app.db` 里。

## 步骤

1. 安装命令行：

   ```bash
   go install github.com/qq1060656096/drugox/cmd/drugox@0.4.x
   drugox version
   ```

   提示找不到 `drugox` 时，把 `$(go env GOPATH)/bin` 加进 `PATH`。本教程使用 `0.4.x` 分支。生成项目和添加模块时使用同一版本的命令行，后续代码才与样板一致。

2. 在想存放项目的目录生成项目：

   ```bash
   drugox new library --profile lite --mod-path example.com/library
   ```

   drugox 创建 `library/`，把自己的版本写进项目的 `go.mod`，再运行 `go mod tidy`（第一次会下载依赖）。最后打印的“下一步”就是接下来的几步。

3. 进入项目，执行迁移：

   ```bash
   cd library
   make init
   ```

   `make init` 运行 `go run ./cmd/app migrate up`，在 `runtime/app.db` 里建出 `books` 表。它可以重复执行，不会清空数据。

4. 用命令行登记一本书：

   ```bash
   go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code" --copies 2
   ```

   打印保存后的图书，ISBN 去掉了连字符：

   ```json
   {
     "id": 1,
     "isbn": "9780132350884",
     "title": "Clean Code",
     "copies": 2,
     "available": 2,
     ...
   }
   ```

   换一种写法再登记一次，命令报错，退出码是 1：

   ```bash
   go run ./cmd/app book add --isbn "978 0132350884" --title "Another"
   # 错误：ISBN 9780132350884 已经登记过，是图书 1
   ```

5. 启动 HTTP 服务：

   ```bash
   go run ./cmd/app serve
   ```

   日志里有 `msg="http server started" ... addr=[::]:8080`。`make run` 也能启动服务，改了代码后它会自动重启（第一次运行时把 air 装进 `./bin`）。

6. 另开一个终端，查这本书：

   ```bash
   curl -s localhost:8080/books/1
   # {"id":1,"isbn":"9780132350884","title":"Clean Code","copies":2,"available":2,...}
   curl -s localhost:8080/books/9
   # {"type":"about:blank","title":"未找到","status":404,"detail":"图书不存在",...}
   curl -s -H 'Accept-Language: en' localhost:8080/books/9
   # {"type":"about:blank","title":"Not Found","status":404,"detail":"Book not found",...}
   ```

   出错时返回 RFC 9457 的 problem JSON。提示语按请求的 `Accept-Language` 翻译，请求没带时用项目的默认语言 zh-CN。

7. 回到第一个终端按 Ctrl+C。服务不再接新请求，等正在处理的请求结束后退出。

生成项目的 `README.md` 里，“示例”一节还演示了修改、删除和分页查询图书。

## 进一步了解

- **生成了哪些东西**：

  ```text
  cmd/app/main.go          入口：调用 app.Main，在 Modules 里注册模块
  config/config.yaml       配置：组件的段和模块的段
  internal/module/book/    图书模块：module.go 负责组装，代码分 entry、service、biz、data 四层
  internal/infra/idbtest/  给模块的测试准备数据库和缓存
  migrations/default/      业务库的迁移
  translations/            项目级翻译，可以覆盖框架和模块的译文
  docs/agent/              给 AI 编程助手看的说明
  .drugox.yaml             生成时选的能力，module new 会读它
  ```

- **一个程序，多个子命令**：`go run ./cmd/app --help` 列出全部子命令。`serve`、`migrate`、`queue` 等是 app 自带的，`book` 是图书模块加的。部署时也是同一个程序，按子命令跑成不同的进程，见 [app：命令行](../../app/README.md#命令行)。
- **换数据库，加缓存和队列**：用 `drugox new` 的 `--db`、`--cache`、`--queue`，见 [drugox 命令行：创建项目](../../cmd/drugox/README.md#创建项目)。项目已经生成了、后来才要缓存或队列时，不用重新生成：在项目里执行 `drugox cache add`、`drugox queue add`。用 MySQL 等数据库时，先 `cp .env.example .env`，再用 `make up` 启动容器，然后 `make init`。
- **更小的起点和空项目**：`drugox profile list` 列出能选的九种项目。只想先看一个请求怎么进到处理器，用 `drugox new hi --profile hello --mod-path example.com/hi`：项目里只有 HTTP、配置、日志、多语言和一个 `hello` 模块（`GET /hello` 返回翻译后的问候），不需要 C 编译器，也没有迁移要执行；照生成项目 README 的“运行”和“示例”做。它没有数据库，所以不接受 `--db`、`--cache`、`--queue`，项目里也不能用 `module new`、`migrate new`。要写自己的带数据库的模块，从不写 `--profile` 的空项目（profile `empty`）开始，[第 8 章](08-existing-kafka.md)就是这样做的。
- **版本固定在项目里**：项目的 `go.mod` 用 `tool` 指令记下了生成它的 drugox 版本。教程里直接用刚装好的 `drugox`，两边版本一样。以后全局的 `drugox` 换了版本，或者在没装 `drugox` 的机器上打开项目时，在项目里把 `drugox` 换成 `go tool drugox`，用的就是项目自己的版本。升级见[升级 drugox](../guides/upgrade.md)。
- **输出的语言**：项目配置里的 `lang.default_language` 是 zh-CN，所以命令行的输出是中文；HTTP 按请求的 `Accept-Language` 选择语言。见 [app：命令行的语言](../../app/README.md#命令行的语言)、[mlang](../../mlang/README.md)。
- **装不上、编译不过**：见[常见问题：安装和生成](../guides/troubleshooting.md#安装和生成)、[常见问题：编译](../guides/troubleshooting.md#编译)。

## 相关概念

- [架构概览：三个部分](../architecture.md#三个部分)：drugox 命令行、app 和 m 开头的组件各管什么。
- [架构概览：应用内核和模块](../architecture.md#应用内核和模块)：模块怎么声明，应用从启动到退出经过哪几步。
- [app：健康检查](../../app/README.md#健康检查)：`/healthz` 和 `/readyz`。

下一章：[第 2 章 写自己的模块：书评](02-module.md)
