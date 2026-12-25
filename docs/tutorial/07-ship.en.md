# Chapter 7 Going live

[简体中文](07-ship.md) | English

Package the library from chapters 1 and 2 as an image and run it through the deployment steps in order: check the configuration, run migrations, start the service, confirm it is ready, and shut it down gracefully. This chapter only shows how to do it once; the rules behind each step are in [Deployment and operations](../guides/deploy.md) (in Chinese).

## Goal

- Build the image.
- Check the configuration and run migrations before starting the service, in deployment order.
- Confirm the service is ready with the health checks, and shut it down gracefully with SIGTERM.

## Prerequisites

- The `library` project as left at the end of chapter 2.
- Docker.

## Steps

1. Build the image:

   ```bash
   make docker-build      # the image is named after the project: library
   ```

   The image holds only the program, `config/` and `translations/`. It runs as a non-root user, its entry point is `/app/app`, and its default command is `serve`. To run another command, write the subcommand after the image name.

2. Create a volume for the SQLite database. The database is under `/app/runtime` in the container, and the data must outlive the container:

   ```bash
   docker volume create library-data
   ```

3. Check the configuration:

   ```bash
   docker run --rm -e APP_ENV=prod library config check
   ```

   It loads the configuration, expands environment variables, validates every section and prints the effective configuration with passwords masked. It does not connect to the database and exits with a non-zero code on errors, so it fits in a pipeline.

4. Run migrations:

   ```bash
   docker run --rm -e APP_ENV=prod -v library-data:/app/runtime library migrate up
   ```

   Run migrations once, from one place only; do not put them in every replica's start command.

5. Start the service and confirm it is ready:

   ```bash
   docker run -d --name library -e APP_ENV=prod -v library-data:/app/runtime -p 8080:8080 library
   curl localhost:8080/readyz    # {"status":"ok","checks":{"database":"ok"}}
   docker exec library /app/app book add --isbn 9780132350884 --title "Clean Code" --copies 2
   curl localhost:8080/books/1
   ```

   `/healthz` is the liveness probe: 200 while the process is alive. `/readyz` is the readiness probe: it pings the database and returns 503 when it cannot reach it. The image has no shell, so `docker exec` runs the program `/app/app` directly.

6. Shut down gracefully:

   ```bash
   docker stop library                                   # sends SIGTERM
   docker inspect library --format '{{.State.ExitCode}}'  # 0
   ```

   On SIGTERM, `serve` stops accepting new connections at once, waits for the requests in progress to finish, and exits. `docker stop` waits only 10 seconds by default before killing the process, which is shorter than the default `http.shutdown_timeout` of 30 seconds. In production the grace period must be longer than that.

7. A project with a message queue has two more deployment steps and one more kind of process. After the migrations and before starting, run:

   ```bash
   docker run --rm -e APP_ENV=prod library queue topic create --all
   docker run --rm -e APP_ENV=prod library queue consumer create --all
   ```

   Consumers are separate processes: `docker run -d ... library queue consumer run --all`. When the queue backend is the database and the database is SQLite, mount the same volume. Background jobs (such as `notice:relay` from chapter 5) are started on schedule by crontab or a Kubernetes CronJob as `job run <module>:<job>`, and exit when done.

## Expand your understanding

- **Rules for the deployment order**: run migrations once, keep migrations compatible with the old version still running, create topics and consumer groups on every deployment, and look first with `--dry-run`, see [Deployment: deployment order](../guides/deploy.md#部署顺序) (in Chinese).
- **Kubernetes probes, preStop and the grace period**: see [Deployment: health checks and shutdown](../guides/deploy.md#健康检查和关闭) (in Chinese).
- **Running several instances**: SQLite runs on one machine only, the `memory` cache must become Redis, and consumers are limited by the partition count, see [Deployment: multiple instances](../guides/deploy.md#多实例) (in Chinese). For moving an existing project to MySQL and Redis, see [From a small project to a big one: move to MySQL and Redis](../grow/05-scale.en.md).
- **Configuration that changes per environment**: write `${VAR}` in the configuration and pass environment variables at deployment, see [Deployment: configuration](../guides/deploy.md#配置) (in Chinese).
- **Projects with only some built-in commands**: the program in the image has no `migrate` and similar commands; run the deployment steps with the program built by `make build-ops`, see [Deployment: building](../guides/deploy.md#构建) (in Chinese).
- **Upgrading and troubleshooting**: to upgrade drugox see [Upgrading](../guides/upgrade.md), and for common problems see [Troubleshooting](../guides/troubleshooting.md) (in Chinese).

## Related concepts

- [app: lifecycle](../../app/README.md#生命周期) (in Chinese): `New`, `Boot`, `Run` and `Shutdown`.
- [app: health checks](../../app/README.md#健康检查) (in Chinese)

Previous: [Chapter 6 Running several branches: multi-tenancy](06-multitenancy.en.md) · Next: [Chapter 8 Connecting a legacy system: consuming an existing Kafka](08-existing-kafka.en.md)
