# profile 调整：hello 回到早期，其余 profile 不带多租户

## 目标

做完后：

- `drugox new x --profile hello` 得到早期那样的项目：只有 HTTP、配置、日志、多语言，带一个 `hello` 模块，`GET /hello` 返回翻译后的问候；没有数据库、缓存、队列，没有迁移目录。
- 新增 profile `empty`：没有模块、带数据库的空项目（就是现在叫 `hello` 的那个），不写 `--profile` 时默认用它。
- `empty`、`lite`、`queue`、`standard`、`standard-queue` 和模块样板 `templates/module` 里没有任何多租户的东西：配置是 `database.default.default`，迁移在 `migrations/default/`，模块用 `a.DB.MustDefault()`，仓储收 `*gorm.DB`，没有 `internal/infra/idb`。
- `saas` 自己带 `internal/infra/idb` 和租户库：共享库分组叫 `default`，租户库分组叫 `tenant`。
- `--db`、`--cache`、`--queue` 仍是 `drugox new` 的参数；`hello` 不接受它们。
- `go test ./...`、四种数据库标签下的 `./templates/...`、端到端测试全部通过。

## 现状

**影响面**

- 分组名 `business` 是 `templates/doc.go` 的常量 `BusinessGroup`，`cmd/drugox/internal/cli/module_new.go`、`migrate.go` 用它；每个 profile 的 `config/config.yaml.tmpl`、`migrations/business/`、`internal/infra/idb/doc.go`（`Group = "business"`）里也有。
- 每个 profile 和 `templates/module` 各有一份 `internal/infra/idb`（10 个文件，含 `idbtest`）。模块通过它拿库：`idb.New(a.DB, data.Tenancy)`，命令行用 `idb.Flags`、`idb.CommandContext`，错误处理认 `idb.ErrUnknownTenant`。引用它的模块文件：`lite` 7 个、`queue` 10 个、`standard` 13 个、`standard-queue` 和 `saas` 各 20 个。
- 每个 profile 的配置里都有 `tenant:` 段（按请求头 `x-tenant-id` 识别租户）和缓存 bin `tenant`。
- 现在的 `hello` 是空项目：没有模块，有数据库。教程第 8 章（`drugox new mall-worker --queue kafka --commands queue,config,version`）、`cmd/drugox/README.md` 的“创建项目”、端到端测试里不带 `--profile` 的 `newProject` 都靠它。
- 手工把生成的模块改成分租户，现在只要改一个常量（`const Tenancy = idb.NoTenant`）。这写在 `idb/doc.go` 的“把模块改成分租户”、教程第 6 章第 7 步里，端到端测试的 `tenantRowsByHand`、`tenantDBsByHand`（`cmd/drugox/e2e_business_test.go`）照着做。

**怎么接起来的**

- `cmd/drugox/internal/cli/profile.go` 的 `profiles` 列出每个 profile 的名字、模块、默认的缓存和队列；`defaultProfile` 是不写 `--profile` 时用的。`resolveStack` 把参数和 profile 的默认值合成 `stack`（`DB`、`Cache`、`Queue`、`Profile`），写进项目的 `.drugox.yaml`。
- `new.go` 的 `generateProject` 整个复制 `templates.Profile(<名字>)`；`module_new.go` 从 `templates.Module()` 复制 `internal/module/product`，`checkModuleConfig` 要求项目里有 `internal/infra/idb` 和 `database.<BusinessGroup>`。
- 应用没有 `database` 配置时能启动：`app/new.go` 里 `len(s.database) > 0` 才建库。

**测试现状**

- `go test ./templates/`：`TestProfilesInSync`（同路径文件在各 profile 和样板里一字不差，例外写在 `templates/profiles_test.go` 的 `different`、`only`）、`TestProfilesHaveNoBusinessConditions`、`TestModuleLayout`（`templates/layout_test.go`）。
- `go test ./templates/...`：每个 profile 和样板自己的测试，45 个包；数据层测试用 `idbtest` 建临时库。加 `-tags drugox_mysql|drugox_postgres|drugox_sqlserver|drugox_oracle` 各再跑一遍（没设 `IDB_TEST_<数据库>_DSN` 时连库的测试跳过）。
- `go test ./cmd/drugox/internal/cli/`：生成器的单元测试，`new_test.go`、`module_new_test.go` 对生成结果有大量断言，含 `idb`、`tenant`。
- `go test -tags e2e -count=1 -timeout 30m ./cmd/drugox/`：端到端测试，约 5 分钟。
- `go test ./docs/`：所有 Markdown 的链接和中英文对应。

**好几处都要动的文件**

- `templates/profiles_test.go`：第 1、4、8、9、12 章都改，所以它们分在不同的篇，或者标了依赖。
- `cmd/drugox/internal/cli/translations/zh-CN.toml`：第 1、5、9 章都改，分在不同的篇。
- 同一个模块在几个 profile 里各有一份，必须一字不差，所以按“改什么”分章，不按 profile 分章。

## 确认过的结论

1. `hello` 回到早期的样子。早期的文件在提交 `c00cb45` 之前的 `profiles/hello/`，用 `git show 'c00cb45^':profiles/hello/<路径>` 看。
2. 空项目留着，做成第七个 profile，叫 `empty`，并且是默认的 profile。
3. `hello` 不接受 `--db`、`--cache`、`--queue`，写了就报错；在 `hello` 项目里执行 `module new` 也拒绝，提示换别的 profile 生成。
4. 非 saas 的模块直接用 `a.DB.MustDefault()`，不留薄的 `idb`。
5. saas 的共享库分组叫 `default`，租户库分组叫 `tenant`。
6. `--db`、`--cache`、`--queue` 保留为参数。
7. 测试用的连库工具放在 `internal/infra/idbtest`，六个带数据库的 profile 共用（`hello` 没有数据库，不带它）。
8. 样板 `product` 用 `a.DB.MustDefault()`；在 saas 项目里生成的模块落在共享库。
9. 对照测试里，saas 的模块最后按文件列进“允许不同”的名单，不整目录豁免。

## 写计划时发现、确认时没讲到的两点

- **`idbtest` 不是挪个位置就行。** 它的每个函数都收 `idb.Tenancy`，所以要新写一份不分租户的 `internal/infra/idbtest`；saas 的模块仍用分租户的 `internal/infra/idb/idbtest`，后者改成调用前者连库。见第 3、10 章。
- **手工分租户的步骤会变长。** 生成的模块不再经过 `idb`，在 saas 项目里把它改成每个租户一个库，不再是改一个常量，而是照 `book` 模块改数据层、组装和入口几处。`idb` 的包文档、教程第 6 章第 7 步、端到端测试都要重写这一段。见第 10、11、12 章。

## 中途的状态

- 端到端测试从第 5 章起会有失败的用例（它照旧的手工步骤改生成的模块），到第 12 章修好。中间各章只要求 `go vet -tags e2e ./cmd/...` 通过。
- 文档（教程、各 README）到第 11 章才统一改；中间各章只修会让 `go test ./docs/` 失败的链接。

## 这次不做

- 不做客户库结构的 profile。
- `queue` 不改名 `lite-queue`。
- 不动 `mdb`、`mmigrate`、`mtenant`、`app` 等框架包（它们的文档用 `business` 举例，不要改）。
- 不合并 `main`，不打标签，不提交、不推送（等用户说）。
- 不为老项目做兼容，只在升级指南里加改名说明。

# 目录

## 第1篇 改名（不改行为）

### 第1章 空项目 hello 改名 empty 并设为默认
- 1.1 目录 `templates/profiles/hello` 改名 `empty`，改里面的导入路径和 profile 名
- 1.2 生成器的 profile 表、默认 profile、说明文字和翻译
- 1.3 测试、对照测试的名单、会断的链接

### 第2章 分组 business 改叫 default（依赖第1章）
- 2.1 常量 `BusinessGroup` 改成 `DefaultGroup = "default"`
- 2.2 六个 profile 和样板的配置、迁移目录、`idb.Group`、注释
- 2.3 生成器和端到端测试里写死的 `business`

## 第2篇 样板

### 第3章 新写不分租户的 idbtest
- 3.1 定接口：建临时库、跑 `default` 分组的迁移、给出 `*gorm.DB` 和缓存
- 3.2 六个 profile 和样板各放一份，五种数据库各一个驱动文件
- 3.3 包自己的测试

### 第4章 对照测试暂时放宽 saas 的模块
- 4.1 `different`、`only` 支持以 `/` 结尾的目录条目
- 4.2 saas 的 `internal/module/` 暂时整目录允许不同，标明第 12 章收紧

### 第5章 模块样板 product 不分租户（依赖第3章）
- 5.1 数据层收 `*gorm.DB`，组装用 `a.DB.MustDefault()` 和缓存 bin `default`
- 5.2 入口去掉 `--tenant-id` 和租户错误的处理
- 5.3 测试改用新的 `idbtest`，删掉样板里的 `idb`
- 5.4 `module new` 不再要求 `internal/infra/idb`，改说明文字和翻译

## 第3篇 四个图书 profile 去掉租户

### 第6章 book、bookimport 模块不分租户
- 6.1 以 `lite` 的 `book` 为准改好
- 6.2 同步到 `queue`、`standard`、`standard-queue`
- 6.3 `queue` 的 `bookimport`

### 第7章 lending、notice 模块不分租户（依赖第6章）
- 7.1 以 `standard-queue` 为准改好 `lending`、`notice`
- 7.2 `lending` 同步到 `standard`

### 第8章 删掉 idb 和租户配置，改项目文档（依赖第6、7章）
- 8.1 五个非 saas 的 profile 删掉 `internal/infra/idb`
- 8.2 配置去掉 `tenant:` 段和缓存 bin `tenant`，改注释
- 8.3 README、`AGENTS.md`、`docs/agent/` 不提租户（`docs/agent/` 六份一致，含 saas）
- 8.4 对照测试的名单、生成器的单元测试

## 第4篇 hello 和 saas

### 第9章 hello 照早期重写，生成器支持没有数据库的 profile
- 9.1 生成器：没有数据库的 profile、参数检查、`.drugox.yaml`、`module new` 和 `migrate new` 的拒绝
- 9.2 照早期的文件写 `templates/profiles/hello`
- 9.3 对照测试和布局测试的例外
- 9.4 单元测试、翻译

### 第10章 saas 的 idb 收尾
- 10.1 `idb/idbtest` 改成调用新的 `idbtest` 连库
- 10.2 重写包文档的“把模块改成分租户”
- 10.3 配置注释、README 里共享库和租户库的说法

## 第5篇 收尾

### 第11章 文档
- 11.1 教程（中英文）：第 1 到 6 章的路径和写法，第 6 章第 7 步，目录页的表
- 11.2 根 README、`docs/README.md`、`cmd/drugox/README.md`：七个 profile
- 11.3 `AGENTS.md`、`templates/README.md`、`templates/doc.go` 的包文档、架构说明
- 11.4 升级指南加改名说明

### 第12章 端到端测试、名单收紧、全量验证（依赖第11章）
- 12.1 端到端测试跟上新的生成结果，加 `hello` 的用例
- 12.2 手工分租户的用例照新的文档步骤重写
- 12.3 对照测试的名单从目录收紧到文件
- 12.4 全量验证
