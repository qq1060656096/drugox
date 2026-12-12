# drugox-queue

简体中文 | [English](README.en.md)

基于 [drugox](https://github.com/qq1060656096/drugox) 的 Go 应用：HTTP、配置、日志、多语言，加上存在 SQLite 文件里的消息队列，不需要 MySQL 和 Redis。开发约定见 [AGENTS.md](AGENTS.md)。

## 运行

需要 Go 1.27 及以上，以及 C 编译器：队列的 SQLite 驱动要 cgo（macOS 装 Xcode 命令行工具，Linux 装 gcc，Windows 用 MinGW 或 WSL）。

```bash
cp .env.example .env   # 本地环境变量，按需修改
make migrate           # 建 runtime/ 目录和队列的表，再建配置里声明的 topic
make run               # 热重载运行 HTTP 服务，第一次会把 air 安装到 ./bin
```

另开一个终端运行消费者，`serve` 不处理消息：

```bash
make consumer          # Ctrl-C 停止；不热重载，改了代码后重新执行
```

修改 `.go`、`.yaml`、`.toml` 文件后 HTTP 服务会自动重新编译、重启。不想用热重载时直接运行：

```bash
go run ./cmd/app serve
```

试一下（默认语言是中文，`Accept-Language` 或 `?lang=en` 可以切换语言）：

```bash
curl http://localhost:8080/healthz
curl 'http://localhost:8080/hello?name=Gopher'                                   # {"message":"你好，Gopher！"}
curl -X POST http://localhost:8080/webhooks/github -d '{"action":"opened"}'      # 202 {"partition":2,"position":"0"}，消费者的终端里出现 webhook processed
curl -X POST http://localhost:8080/webhooks/github -d 'not json'                 # 也是 202，消费者把它放进死信
go run ./cmd/app queue dead-letter show webhook_process --limit 10                # 查看死信和错误信息
```

## 测试

```bash
make test    # 单元测试
make check   # 提交前检查：格式 + vet + lint + 单元测试
```

## 构建

编译成可执行文件，在项目根目录运行（配置文件、库文件按当前目录查找）：

```bash
make build
./bin/drugox-queue migrate up && ./bin/drugox-queue queue topic create
./bin/drugox-queue serve                  # 一个进程
./bin/drugox-queue queue consumer run     # 另一个进程
```

开了 cgo，不能直接交叉编译：在目标平台上编译，或者用 Docker 镜像。

构建生产镜像并运行（镜像里只有可执行文件、`config/` 和项目级 `translations/`，以非 root 用户运行）。两个容器挂同一个 volume 到 `/app/runtime`，共用队列的库文件：

```bash
make docker-build
docker volume create drugox-queue-runtime
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue migrate up
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue queue topic create
docker run -d -p 8080:8080 -e APP_ENV=prod -v drugox-queue-runtime:/app/runtime drugox-queue
docker run -d -e APP_ENV=prod -v drugox-queue-runtime:/app/runtime drugox-queue queue consumer run
```

镜像里没有 `.env`，配置里引用的环境变量用 `docker run -e` 或编排工具传入。SQLite 只能单机使用：两个容器要在同一台机器上，volume 不要放在 NFS 等网络文件系统上。
