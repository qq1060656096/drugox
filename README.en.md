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

Start with the [tutorial](docs/tutorial/README.en.md). Apart from this README and the tutorial, the documentation is in Chinese; its index is the [documentation home page](docs/README.md).

## License

[Apache License 2.0](LICENSE)
