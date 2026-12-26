# 升级 drugox

这篇讲怎么把一个已经生成的项目升级到新版本的 drugox。先记住两点：

- **升级只换框架，不换生成的代码。** `app` 和各组件包随 `go.mod` 里的版本变；项目里生成出来的文件（`Makefile`、`Dockerfile`、配置、`internal/infra/` 下的基础库、各个模块）属于项目，不会跟着变，要不要照新版本改由你决定。
- **0.x 不保证兼容。** drugox 还在 0.x，版本之间（包括同一个 0.y.x 里的版本）配置项、命令和 API 都可能改名或删掉，升级前先看改了什么。

命令在生成项目的根目录运行。

## 版本在哪里

生成的项目，`go.mod` 里有两行：

```text
require github.com/qq1060656096/drugox v0.4.1
tool github.com/qq1060656096/drugox/cmd/drugox
```

`tool` 指令让 `go tool drugox` 用的就是 `require` 里的版本，所以在项目里生成模块和迁移，总是和项目依赖的框架一致。全局装的 `drugox` 版本不同时，`module new` 会报错并提示改用 `go tool drugox`。

查看版本：

```bash
go list -m github.com/qq1060656096/drugox   # 项目依赖的版本
go tool drugox version                      # 项目里的命令行，和上面一致
```

## 升级步骤

**1. 看改了什么。** 发布的版本是仓库的 tag，两个版本之间的改动看提交记录（在 drugox 仓库里执行），`<旧版本>` 是项目现在依赖的版本，`<新版本>` 是要升到的版本。提交信息按 Conventional Commits 写，类型后面带 `!` 的（如 `feat(mdb)!:`）是不兼容的改动，升级时逐条看：

```bash
git log --oneline <旧版本>..<新版本> | grep '!:'
```

`fix(templates)` 修的是生成的代码，已经生成的项目不会跟着变，要照着自己改。

**2. 换版本。**

```bash
go get github.com/qq1060656096/drugox@<新版本>
go mod tidy
```

`go tool drugox` 跟着一起换，不用另外装。

**3. 检查。**

```bash
make check                        # 格式、vet、lint、单元测试
go run ./cmd/app config check     # 新版本可能加了配置项、改了校验，不通过时启动也会失败
go run ./cmd/app migrate status   # 数据库的状态，升级本身不加迁移
go run ./cmd/app version          # drugox 一行是新版本
```

用数据库或 Kafka 做队列的项目，再用 `queue topic create --all --dry-run`、`queue consumer list` 看队列的配置是否还对得上；都没问题后启动 `serve` 访问 `/readyz`，并运行一次 `queue consumer run`。

编译不过、配置校验不过时，按错误改项目的代码和配置；改名的地方在提交记录里能找到。

**4. 对照新版本生成的文件（按需）。** 生成的文件不会自动更新。想用新版本的 profile 里的改进（`Makefile` 的新目标、`Dockerfile` 的改动、新的配置写法）时，用新版本的命令行、同样的参数生成一个参照项目，再对比。profile 内嵌在命令行里，所以要运行新版本的 `drugox`，不能只改 `--drugox-version`：

```bash
go run github.com/qq1060656096/drugox/cmd/drugox@<新版本> new /tmp/ref --mod-path <本项目的模块路径> --name <本项目的名字> [和本项目相同的 --profile、--db、--cache、--queue、--commands]
diff -ru /tmp/ref/Makefile Makefile
diff -ru /tmp/ref/internal/infra internal/infra
```

不带 `--name` 时项目名取目录名 `ref`，应用名、库名都会不同，对比时满是无关的差别。用到的参数见项目的 `.drugox.yaml`；`--commands` 的列表在 `cmd/app/main.go` 的 `BuiltinCommands` 里。要看新版本生成的模块和旧模块有什么不同，在参照项目里用 `go tool drugox module new` 生成一个同名的模块再对比。只挑需要的改过来，不用整份覆盖。

**5. 框架带来的表结构（按需）。** 用数据库做消息队列后端的项目，队列的表是生成项目时从 `mqueue/database` 复制进 `migrations/queue/` 的迁移。新版本的表结构变了时，不改已经执行过的迁移，新增一个迁移补上差别：

```bash
go tool drugox migrate new mqueue <迁移名> --group queue --driver <数据库>
```

新的表结构在 `mqueue/database/schema/<数据库>.sql`（或者 `database.Schema("<数据库>")`），和项目里的迁移对比着写。

改了列名、主键这类变化，表里还没消费的消息不能直接带过去，按这个顺序做：停掉生产者（`serve` 和发消息的任务），等消费者把积压处理完（`queue consumer lag` 为 0），停掉消费者，执行新的迁移（删掉旧表、按新结构重建，或者改列名），再 `queue topic create --all`、`queue consumer create --all`，最后用新版本启动。

## 升级全局的 drugox

全局的 `drugox` 只用来创建新项目，新项目依赖它自己的版本：

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
drugox version
```

创建项目时要依赖别的版本，用 `drugox new --drugox-version <版本>`。已有的项目不受全局命令影响，在项目里一直用 `go tool drugox`。
