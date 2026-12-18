# drugox 0.3.x

[简体中文](README.md) | English

drugox is a framework and scaffolding tool for modular Go backend services. When you generate a project, you choose the business database, cache, message queue, and whether each tenant gets its own database. The default combination needs no external services. You write the business logic in modules and register them explicitly in the application entry point. The framework loads configuration, starts the modules, and releases resources on shutdown.

## Quick start: run a book example

You need Go 1.27 or later and a C compiler (the SQLite driver uses cgo).

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
drugox new library --example lite --mod-path example.com/library
cd library
make init
go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code"
go run ./cmd/app serve
```

In another terminal:

```bash
curl -s localhost:8080/books/1    # returns book 1 as JSON
```

For what each step does and what to do when one fails, see [Chapter 1 of the tutorial](docs/tutorial/01-run.en.md); to write your own module next, see [Chapter 2](docs/tutorial/02-module.en.md).

## Documentation

Apart from this README and the tutorial, the documentation is in Chinese. Start from the [documentation index](docs/README.md):

- **[Tutorial](docs/tutorial/README.en.md)**: follow the book examples from your first project to message queues, transactions, multi-tenancy and going live.
- **Component reference**: the README in each package directory explains how to use the package: `app` is the application kernel, the packages starting with `m` are the components, and [`cmd/drugox`](cmd/drugox/README.md) is the CLI. See [the component reference](docs/README.md#组件参考).
- **Operations**: [deployment and operations](docs/guides/deploy.md), [upgrading drugox](docs/guides/upgrade.md), [troubleshooting](docs/guides/troubleshooting.md).

## Contributing

- The conventions for code, comments and documentation are in [AGENTS.md](AGENTS.md): which language to use, how files are organized, and where each kind of documentation goes.
- After changing the project skeleton, the module template or the book examples, run the commands in [templates: checks after changes](templates/README.md#修改后检查).
- Run `go test ./...` in the repository root before you commit.

## Getting help

- Check [troubleshooting](docs/guides/troubleshooting.md) first: it lists common errors and their fixes by the stage where they appear.
- If you find no answer, or you found a bug, ask on [GitHub Issues](https://github.com/qq1060656096/drugox/issues). Include the output of `drugox version` and `go version`, and the steps that reproduce the problem.

## License

[Apache License 2.0](LICENSE)
