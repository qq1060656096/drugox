# drugox 0.3.x

[简体中文](README.md) | English

drugox is a framework and scaffolding tool for modular Go backend services. When you generate a project, you choose the business database, cache, message queue, and whether each tenant gets its own database. The default combination needs no external services. You write the business logic in modules and register them explicitly in the application entry point. The framework loads configuration, starts the modules, and releases resources on shutdown.

## Installation

You need Go 1.27 or later and a C compiler (the SQLite driver uses cgo):

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
```

Then start with [Chapter 1 of the tutorial](docs/tutorial/01-run.en.md): generate the book example project and run it from the command line and over HTTP.

## Documentation

Apart from this README and the tutorial, the documentation is in Chinese. All of it starts from the [documentation home page](docs/README.md):

- [Tutorial](docs/tutorial/README.en.md): follow the book examples from your first project all the way to going live.
- [Component reference](docs/README.md#组件参考): how to use each package.
- [Operations](docs/README.md#运维): deployment, upgrading and troubleshooting.
- [Design](docs/README.md#原理): how the parts fit together, and what each component deliberately does not do.
- [Contributing](docs/README.md#参与开发), [getting help](docs/README.md#求助)

## License

[Apache License 2.0](LICENSE)
