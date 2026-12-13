# drugox-hello

[简体中文](README.md) | English

A Go application based on [drugox](https://github.com/qq1060656096/drugox): HTTP, configuration, logging, and multilingual support. See [AGENTS.md](AGENTS.md) for development conventions.

## Run

Requires Go 1.27 or later.

```bash
cp .env.example .env   # local environment variables, edit as needed
make run               # run with hot reload; the first run installs air into ./bin
```

After you change a `.go`, `.yaml`, or `.toml` file, the app is rebuilt and restarted automatically. To run without hot reload:

```bash
go run ./cmd/app serve
```

Try it out (the default language is Chinese; use `Accept-Language` or `?lang=en` to switch):

```bash
curl http://localhost:8080/healthz
curl 'http://localhost:8080/hello?name=Gopher'                           # {"message":"你好，Gopher！"}
curl -H 'Accept-Language: en' 'http://localhost:8080/hello?name=Gopher'  # {"message":"Hi, Gopher!"}
```

## Test

```bash
make test    # unit tests
make check   # pre-commit checks: format + vet + lint + unit tests
```

## Build

Build an executable and run it from the project root (config files are looked up relative to the current directory):

```bash
make build
./bin/drugox-hello serve
```

Build and run the production image (it contains only the executable, `config/`, and the project-level `translations/`, and runs as a non-root user):

```bash
make docker-build
docker run --rm -p 8080:8080 -e APP_ENV=prod drugox-hello
```

The image has no `.env`. Pass the environment variables referenced in the config with `docker run -e` or your orchestrator.
