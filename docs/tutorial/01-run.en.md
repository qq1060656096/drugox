# Chapter 1 Install and run the library

[简体中文](01-run.md) | English

In this chapter you install the drugox CLI, generate the library project (profile `lite`), register a book from the command line, and fetch it over HTTP.

## Goal

- Install the `drugox` CLI.
- Generate a project that runs, and know what it is made of.
- Call the book module once from the command line and once over HTTP.

## Prerequisites

- Go 1.27 or later; check with `go version`.
- A C compiler, because the SQLite driver uses cgo. On macOS run `xcode-select --install`; on Debian or Ubuntu install `gcc`.
- No database, Redis or Docker: the `lite` profile uses SQLite and keeps its data in the project's `runtime/app.db`.

## Steps

1. Install the CLI:

   ```bash
   go install github.com/qq1060656096/drugox/cmd/drugox@0.4.x
   drugox version
   ```

   If `drugox` is not found, add `$(go env GOPATH)/bin` to your `PATH`. This tutorial uses the `0.4.x` branch. Use the same CLI version when creating projects and adding modules so the generated files match the examples.

2. Generate the project in the directory where you keep projects:

   ```bash
   drugox new library --profile lite --mod-path example.com/library
   ```

   drugox creates `library/`, writes its own version into the project's `go.mod`, and runs `go mod tidy` (which downloads the dependencies the first time). The "next steps" it prints at the end are the next few steps here.

3. Enter the project and apply the migrations:

   ```bash
   cd library
   make init
   ```

   `make init` runs `go run ./cmd/app migrate up`, which creates the `books` table in `runtime/app.db`. You can run it again at any time; it keeps the data.

4. Register a book from the command line:

   ```bash
   go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code" --copies 2
   ```

   It prints the saved book, with the hyphens removed from the ISBN:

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

   Register it again with the ISBN written another way. The command fails with exit status 1:

   ```bash
   go run ./cmd/app book add --isbn "978 0132350884" --title "Another"
   # 错误：ISBN 9780132350884 已经登记过，是图书 1
   ```

   The message means that ISBN 9780132350884 is already registered as book 1.

5. Start the HTTP server:

   ```bash
   go run ./cmd/app serve
   ```

   The log shows `msg="http server started" ... addr=[::]:8080`. `make run` also starts the server and restarts it when you change the code (the first run installs air into `./bin`).

6. In another terminal, fetch the book:

   ```bash
   curl -s localhost:8080/books/1
   # {"id":1,"isbn":"9780132350884","title":"Clean Code","copies":2,"available":2,...}
   curl -s localhost:8080/books/9
   # {"type":"about:blank","title":"未找到","status":404,"detail":"图书不存在",...}
   curl -s -H 'Accept-Language: en' localhost:8080/books/9
   # {"type":"about:blank","title":"Not Found","status":404,"detail":"Book not found",...}
   ```

   Errors come back as RFC 9457 problem JSON. The messages are translated into the request's `Accept-Language`, or into the project's default language zh-CN when the request does not say.

7. Go back to the first terminal and press Ctrl+C. The server stops accepting requests, waits for the ones in progress, and exits.

The "Example" section of the generated project's `README.en.md` also shows how to update, delete and page through books.

## Expand your understanding

- **What was generated**:

  ```text
  cmd/app/main.go          entry point: calls app.Main and registers the modules in Modules
  config/config.yaml       configuration: sections for the components and for the modules
  internal/module/book/    the book module: module.go wires it up; the code has four layers, entry, service, biz and data
  internal/infra/idbtest/  prepares the database and the cache for the modules' tests
  migrations/default/      migrations of the business database
  translations/            project translations, which can override those of the framework and the modules
  docs/agent/              instructions for AI coding assistants
  .drugox.yaml             the capabilities chosen at generation; module new reads it
  ```

- **One program, many subcommands**: `go run ./cmd/app --help` lists them all. `serve`, `migrate`, `queue` and others come with app; `book` is added by the book module. In production the same program runs as different processes by subcommand; see [app: command line](../../app/README.md#命令行).
- **Another database, a cache, a queue**: use the `--db`, `--cache` and `--queue` flags of `drugox new`; see [drugox CLI: create a project](../../cmd/drugox/README.md#创建项目). When a project that already exists needs a cache or a queue later, do not generate it again: run `drugox cache add` or `drugox queue add` in it. With MySQL or another database server, run `cp .env.example .env`, start the containers with `make up`, then run `make init`.
- **A smaller starting point, and the empty project**: `drugox profile list` lists the nine projects you can start from. To just see how a request reaches a handler, run `drugox new hi --profile hello --mod-path example.com/hi`: the project has only HTTP, configuration, logging, translations and one `hello` module (`GET /hello` returns a translated greeting), needs no C compiler and has no migrations to run; follow the "Run" and "Example" sections of the generated README. It has no database, so it does not accept `--db`, `--cache` or `--queue`, and `module new` and `migrate new` cannot be used in it. To write your own modules with a database, start from the empty project you get without `--profile` (the `empty` profile), as [chapter 8](08-existing-kafka.en.md) does.
- **The version is pinned in the project**: the project's `go.mod` records the drugox version that generated it with a `tool` directive. The tutorial uses the `drugox` you just installed, which is the same version. Once the global `drugox` is a different version, or on a machine without `drugox`, run `go tool drugox` instead of `drugox` inside the project to use the project's own version. To upgrade, see [upgrading drugox](../guides/upgrade.md).
- **The language of the output**: `lang.default_language` in the project's configuration is zh-CN, so the command line prints Chinese; HTTP follows the request's `Accept-Language`. See [app: language of the command line](../../app/README.md#命令行的语言) and [mlang](../../mlang/README.md).
- **Install or build problems**: see [troubleshooting: install and generate](../guides/troubleshooting.md#安装和生成) and [troubleshooting: build](../guides/troubleshooting.md#编译).

## Related concepts

- [Architecture: three parts](../architecture.md#三个部分): what the drugox CLI, app and the components starting with m each do.
- [Architecture: the kernel and modules](../architecture.md#应用内核和模块): how a module is declared, and the stages from start to exit.
- [app: health checks](../../app/README.md#健康检查): `/healthz` and `/readyz`.

Next: [Chapter 2 Write your own module: reviews](02-module.en.md)
