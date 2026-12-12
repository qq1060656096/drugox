# drugox-queue

[简体中文](README.md) | English

A Go application based on [drugox](https://github.com/qq1060656096/drugox): HTTP, configuration, logging, and multilingual support, plus a message queue stored in a SQLite file. No MySQL or Redis needed. See [AGENTS.md](AGENTS.md) for development conventions.

## Run

Requires Go 1.27 or later and a C compiler: the SQLite driver of the queue needs cgo (install the Xcode command line tools on macOS, gcc on Linux, MinGW or WSL on Windows).

```bash
cp .env.example .env   # local environment variables, edit as needed
make migrate           # create runtime/ and the queue tables, then the topics declared in the config
make run               # run the HTTP server with hot reload; the first run installs air into ./bin
```

Run the consumers in another terminal; `serve` does not handle messages:

```bash
make consumer          # Ctrl-C to stop; no hot reload, run it again after changing code
```

After you change a `.go`, `.yaml`, or `.toml` file, the HTTP server is rebuilt and restarted automatically. To run without hot reload:

```bash
go run ./cmd/app serve
```

Try it out (the default language is Chinese; use `Accept-Language` or `?lang=en` to switch):

```bash
curl http://localhost:8080/healthz
curl 'http://localhost:8080/hello?name=Gopher'                                   # {"message":"你好，Gopher！"}
curl -X POST http://localhost:8080/webhooks/github -d '{"action":"opened"}'      # 202 {"partition":2,"position":"0"}; the consumer terminal logs webhook processed
curl -X POST http://localhost:8080/webhooks/github -d 'not json'                 # also 202; the consumer moves it to the dead letter topic
go run ./cmd/app queue dead-letter show webhook_process --limit 10                # show the dead letters and their errors
```

## Test

```bash
make test    # unit tests
make check   # pre-commit checks: format + vet + lint + unit tests
```

## Build

Build an executable and run it from the project root (config files and the database file are looked up relative to the current directory):

```bash
make build
./bin/drugox-queue migrate up && ./bin/drugox-queue queue topic create
./bin/drugox-queue serve                  # one process
./bin/drugox-queue queue consumer run     # another process
```

With cgo enabled you cannot simply cross-compile: build on the target platform or use the Docker image.

Build and run the production image (it contains only the executable, `config/`, and the project-level `translations/`, and runs as a non-root user). Both containers mount the same volume at `/app/runtime` to share the queue database file:

```bash
make docker-build
docker volume create drugox-queue-runtime
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue migrate up
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue queue topic create
docker run -d -p 8080:8080 -e APP_ENV=prod -v drugox-queue-runtime:/app/runtime drugox-queue
docker run -d -e APP_ENV=prod -v drugox-queue-runtime:/app/runtime drugox-queue queue consumer run
```

The image has no `.env`. Pass the environment variables referenced in the config with `docker run -e` or your orchestrator. SQLite works on a single machine only: run both containers on the same host, and do not put the volume on a network file system such as NFS.
