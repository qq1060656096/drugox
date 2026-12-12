# drugox-standard

简体中文 | [English](README.en.md)

基于 [drugox](https://github.com/qq1060656096/drugox) 的 Go 应用：HTTP、配置、日志、多语言、MySQL、Redis、缓存，带一个文章增删改查的示例模块。开发约定见 [AGENTS.md](AGENTS.md)。

## 运行

需要 Docker（带 Compose v2）。

```bash
cp .env.example .env    # 本地环境变量，按需修改
docker compose up       # 启动 MySQL 9.7、Redis 8.8 和应用
```

应用启动前，migrate 服务先执行还没执行的数据库迁移（`go run ./cmd/app migrate up`）；应用用 air 热重载运行：修改 `.go`、`.yaml`、`.toml` 文件后自动重新编译、重启。第一次启动要下载依赖、编译，需要等一会儿。也可以 `make up` 后台启动（等到都健康后返回），`make logs` 看日志，`make down` 停止（数据卷保留）。

宿主机端口默认是应用 8080、MySQL 13306、Redis 16379。端口被占用时在 `.env` 里设置 `APP_PORT`、`MYSQL_PORT`、`REDIS_PORT`，见 `.env.example`。

试一下（默认语言是中文，`Accept-Language` 或 `?lang=en` 可以切换语言）：

```bash
curl http://localhost:8080/readyz                     # {"status":"ok","checks":{"database":"ok","redis":"ok"}}
curl -X POST http://localhost:8080/articles -H 'Content-Type: application/json' \
  -d '{"title":"Hello","body":"World"}'               # 201，新文章，status 默认是 draft
curl http://localhost:8080/articles/1                 # 取一篇文章，缓存 5 分钟
curl 'http://localhost:8080/articles?page=1&size=20'  # 分页列表，新的在前
curl -X PUT http://localhost:8080/articles/1 -H 'Content-Type: application/json' \
  -d '{"title":"Hello v2","body":"World","status":"published"}'
curl -X DELETE http://localhost:8080/articles/1       # 204
curl http://localhost:8080/articles/1                 # 404，{"detail":"记录不存在",...}
```

示例模块也有命令行入口，和 HTTP 接口走同一套校验和业务逻辑（在宿主机运行时去掉前面的 `docker compose exec app`）：

```bash
docker compose exec app go run ./cmd/app article create --title Hello   # 新建文章，打印成 JSON
docker compose exec app go run ./cmd/app article get 1                  # 按 ID 打印一篇文章
```

### 在宿主机运行

需要 Go 1.27 及以上。MySQL 和 Redis 仍然用 compose 启动，应用在宿主机运行：

```bash
docker compose up -d --wait mysql redis
# 把 .env 里的 DB_DEFAULT_DSN、REDIS_ADDR 改成 127.0.0.1:13306、127.0.0.1:16379（见 .env.example 的注释）
go run ./cmd/app migrate up   # 执行数据库迁移
make run                      # 热重载运行，第一次会把 air 安装到 ./bin
```

## 表结构

表结构用 drugox 的数据库迁移管理：项目的迁移文件都放在 `migrations/default/`，各模块的迁移按建的先后排成一条序号线，文件名是 `<序号>_<日期>_<名字>.<模块>.<驱动>.sql`，如 `000001_20261212_create_articles.article._.sql`（驱动写 `_` 表示所有数据库通用）。迁移文件由 `migrations/embed.go` 嵌入程序，由应用的 `migrate up` 命令按序号执行，执行过的不会再执行。迁移只能往前：改表结构时新增一个迁移，不改已经执行过的迁移，做法见 [AGENTS.md](AGENTS.md) 的「表结构」。

```bash
drugox migrate new article add_articles_slug   # 生成下一个序号的迁移文件，写好 SQL 后执行 make migrate
make migrate            # 在 compose 的 MySQL 上执行还没执行的迁移，新增迁移后执行
make migrate-status     # 列出每个库执行到的序号和待执行的迁移
```

`make migrate` 在 compose 的容器里执行，用的是 `.env` 里 compose 的地址；在宿主机运行时（`.env` 已改成宿主机地址）改用 `go run ./cmd/app migrate up`、`go run ./cmd/app migrate status`。

## 测试

```bash
make test               # 单元测试
make test-integration   # 集成测试：启动 compose 里的 MySQL 和 Redis，在临时库上测试
make check              # 提交前检查：格式 + vet + lint + 单元测试
```

## 构建

编译成可执行文件，在项目根目录运行（配置文件按当前目录查找）：

```bash
make build
./bin/drugox-standard serve
```

构建生产镜像并运行（镜像里只有可执行文件、`config/` 和项目级 `translations/`，以非 root 用户运行）：

```bash
make docker-build
docker run --rm -p 8080:8080 -e APP_ENV=prod \
  -e DB_DEFAULT_DSN='user:password@tcp(db-host:3306)/drugox_standard?parseTime=true&loc=Local&charset=utf8mb4' \
  -e REDIS_ADDR=redis-host:6379 \
  drugox-standard
```

镜像里没有 `.env`，配置里引用的环境变量用 `docker run -e` 或编排工具传入。

迁移嵌入在程序里。第一次部署和每次发布新版本前，用同一个镜像执行一次 `migrate up`，成功后再启动或更新应用：

```bash
docker run --rm -e APP_ENV=prod \
  -e DB_DEFAULT_DSN='user:password@tcp(db-host:3306)/drugox_standard?parseTime=true&loc=Local&charset=utf8mb4' \
  -e REDIS_ADDR=redis-host:6379 \
  drugox-standard migrate up
```

`migrate up` 不加锁，几个进程同时执行会互相冲突：在发布流程里单独执行一次，不要写进每个副本的启动命令。
