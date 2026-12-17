# drugox 0.3.x

[简体中文](README.md) | English

drugox is a framework and scaffolding tool for modular Go backend services. When you generate a project, you choose the business database, cache, message queue, and whether each tenant gets its own database. The default combination needs no external services. You write the business logic in modules and register them explicitly in the application entry point. The framework loads configuration, starts the modules, and releases resources on shutdown.

## Quick start: run a book example

Use Go 1.27 or later ([go.mod](go.mod) specifies toolchain `go1.27.5`) and a C compiler (the SQLite driver uses cgo). Install the latest CLI directly from the public Go module. No checkout or GitHub credentials are needed:

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
```

Make sure Go's binary install directory is on your `PATH`, then run this in the directory where you want the project:

```bash
drugox new library --example lite --mod-path example.com/library
```

The scaffolder creates `library/`, writes its own drugox version to the new project's `go.mod` (and pins it as `go tool drugox`), and runs `go mod tidy`. The target directory must not exist or must be empty.

```bash
cd library
make init                       # apply migrations; safe to repeat, keeps the data
go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code"
go run ./cmd/app serve
```

In another terminal:

```bash
curl -s -H 'Accept-Language: en' localhost:8080/books/1
```

It returns book 1 as JSON with the hyphens removed from the ISBN: `"isbn":"9780132350884"`. Register the same book again and the command reports that the ISBN is already registered. The project's `README.en.md` walks through the whole example. The project's default language is zh-CN, so command line messages are in Chinese unless you change `lang.default_language` in `config/config.yaml`.

Next, add your own module with `go tool drugox module new <name>`; see [drugox CLI: add modules and migrations](cmd/drugox/README.md#添加模块和迁移).

## Documentation

Apart from this README, the documentation is in Chinese. Start from the [documentation index](docs/README.md):

- **Tutorial**: follow the book examples from your first project to message queues, transactions, multi-tenancy and going live; see [the tutorial section](docs/README.md#教程).
- **Component reference**: the README in each package directory explains how to use the package: `app` is the application kernel, the packages starting with `m` are the components, and [`cmd/drugox`](cmd/drugox/README.md) is the CLI. See [the component reference](docs/README.md#组件参考).
- **Operations**: [deployment and operations](docs/guides/deploy.md), [upgrading drugox](docs/guides/upgrade.md), [troubleshooting](docs/guides/troubleshooting.md).

## License

[Apache License 2.0](LICENSE)
