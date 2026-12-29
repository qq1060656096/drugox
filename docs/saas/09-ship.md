# 9. 上线

简体中文 | [English](09-ship.en.md)

SQLite 只是本地的文件，只能在一台机器上用。这一章换成 MySQL，换掉开发用的密钥，开两个实例，最后列出上线前还要自己补的东西。

## 换成 MySQL

停掉终端一的服务。在终端二用同样的模块路径生成一个 MySQL 的项目，把写好的模块拷过去：

```bash
cd ..
drugox new shop-mysql --mod-path shop --profile saas --db mysql
cd shop-mysql
cp -R ../shop/internal/module internal/
cp ../shop/cmd/app/main.go cmd/app/
drugox migrate new customer create_customers --group business --driver mysql
```

代码不用改。只有自己写的迁移要按 MySQL 的语法再写一份，把刚才新建的文件的内容换成：

```sql
-- 商家的客户，每个业务库里各有一张
CREATE TABLE customers (
    id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    tenant_id   BIGINT UNSIGNED NOT NULL,                   -- 租户 ID：同一个库里有好几家，读写都要带上它
    name        VARCHAR(100)    NOT NULL,
    description VARCHAR(2000)   NOT NULL DEFAULT '',
    status      VARCHAR(16)     NOT NULL DEFAULT 'active',  -- active 启用，inactive 停用
    created_at  DATETIME(3)     NOT NULL,
    updated_at  DATETIME(3)     NOT NULL,
    PRIMARY KEY (id),
    KEY idx_customers_tenant (tenant_id, id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;
```

用 Docker 启动 MySQL，建表：

```bash
cp .env.example .env
make up
make init
```

首次 `make init` 会在公共库和默认业务库 `shop_biz_01` 建表。跑测试用 `make test`：它让测试在这个 MySQL 里建自己的临时库；直接执行 `go test` 会跳过连数据库的测试，照样显示 `ok`。端口 13306 被占用时，启动前在 `.env` 里同步修改 `MYSQL_PORT`、`DB_DSN` 和 `DB_BUSINESS_DSN`；`make test` 连的端口也取自 `MYSQL_PORT`，不用另改。

这里新建了一个目录，是为了看清楚什么变了、什么没变。真实的项目在原来的仓库里开一个分支，把 `internal/module` 以外的文件覆盖过来。覆盖不会删掉只有 SQLite 才有的文件，要自己删掉 `cmd/app/driver.go`、`internal/infra/idbtest/sqlite.go` 和 `migrations/` 里的 `*.sqlite.sql`，留着会编译不过。然后用 `git diff` 检查，把自己改过的配置补回去。SQLite 里已有的数据要自己导进 MySQL。

所有业务库默认共用 `DB_BUSINESS_DSN` 里的账号和密码，生产环境请使用专用账号。每个库也可以用自己的账号，见[给业务库配单独的账号](08-database.md#给业务库配单独的账号)。换到另一台主机扩库见[第 8 章](08-database.md#用-mysql-时怎么写)。

## 换掉密钥

`.env.example` 里的签名密钥写在仓库里，谁拿到它都能签出任何一家的 token。所以在生产环境用它，应用不肯启动：

```bash
APP_ENV=prod go run ./cmd/app serve
# ... the development secret from .env.example must not be used in prod, ...
```

生成一个自己的：

```bash
openssl rand -base64 48
```

把 `.env` 里的 `APP_ENV` 改成 `prod`，`OAUTH_SIGNING_SECRET` 换成刚才的输出。真正部署时不用 `.env`，把这两项设成环境变量，密钥放在部署平台的密钥管理里。所有实例要用同一个密钥。

## 开两个实例

新的库是空的。登记过的业务库、建过的应用都是库里的数据，不跟着代码走，要重新做一遍：

```bash
go run ./cmd/app tenants database add shop_biz_01 --host 127.0.0.1 --port 13306
go run ./cmd/app tenants database add shop_biz_02 --host 127.0.0.1 --port 13306
go run ./cmd/app migrate up --group business
go run ./cmd/app tenants database open shop_biz_01
go run ./cmd/app tenants database open shop_biz_02
go run ./cmd/app apps create customer --name 客户管理 --paid
go run ./cmd/app apps publish customer
```

终端一和一个新开的终端都进到 `shop-mysql/`，各启动一个：

```bash
go run ./cmd/app serve
HTTP_ADDR=:8081 go run ./cmd/app serve
```

在 8080 上注册、登录，验证码在 8080 那个终端的日志里：

```bash
curl -s localhost:8080/public/sms/send-code --json '{"mobile":"13800000001","purpose":1}'
curl -s localhost:8080/public/tenant/register --json '{"mobile":"13800000001","code":"123456","tenant_name":"商家 A","password":"password-of-a"}'
# {"tenant_code":"GS000001"}
go run ./cmd/app apps grant GS000001 customer
A=$(signin GS000001 13800000001 password-of-a | field access_token)
```

拿着这个 token 去 8081，一样能用：

```bash
curl -s localhost:8081/customers -H "Authorization: Bearer $A" --json '{"name":"王小明"}'
# {"id":1,"name":"王小明",...}
curl -s localhost:8080/customers -H "Authorization: Bearer $A"
# {"items":[{"id":1,"name":"王小明",...}],"total":1,"page":1,"size":20}
```

两个实例、两个业务库，默认的连接池加起来是 200，超过 MySQL 默认的 151 个连接。这里没什么请求，用不满；上线前先照[连接数怎么算](08-database.md#连接数怎么算)把池改小。

两个实例用同一把密钥校验访问令牌，并从同一个公共库读取租户、账号和应用开通状态。客户数据也要指向同一组业务库。

## 上线前要补的

这几样项目里没有做，要自己补：

| 要补的 | 不补会怎样 | 在哪里改 |
| --- | --- | --- |
| 接短信服务 | 用户收不到验证码，能看日志的人却都看得到 | 在 `internal/module/verification/sms` 里写一个 `biz.Sender`，到 `verification/module.go` 的 `NewUsecase` 里换掉 `sms.NewLog` |
| 输错密码锁定 | 密码可以一直试 | `internal/module/oauth/biz` |
| 按 IP 限次 | 换着手机号一直发验证码，拦不住 | 网关，或者自己加一个中间件 |
| 清理过期数据 | 验证码、refresh token 的表越来越大 | 加一个后台任务 |
| 按角色控制接口 | 员工不管分了什么角色，除了管员工和角色、开通和停用应用，什么都能做 | 在模块里查账号的角色（`roles.NewUsecase`），见[第 7 章](07-employees.md#现在做不到的) |
| 改密码、重置密码 | 忘了密码的员工只能删掉重建，注册人忘了就进不来了 | `internal/module/account` |

前四样的细节在生成项目 `README.md` 的“上线前要补的”一节。

## 部署

部署时每次都是这个顺序：

1. `migrate up`：执行迁移，只从一个地方执行一次；
2. 启动或更新每个 `serve`；
3. 有新业务库时，先登记，再执行该库迁移，最后开放注册。
4. 第一次部署，或者加了应用时，执行 `apps create`、`apps publish`。

构建镜像见[教程第 7 章](../tutorial/07-ship.md)，健康检查、优雅关闭、加业务库的完整步骤见[部署和运维](../guides/deploy.md)。

到这里，一个 SaaS 的后台就做完了：商家自己注册，开通要用的应用，登录后各管各的，不够时加业务库、加实例。接下来加自己的业务，每个新模块照[第 5 章](05-module.md)做一遍，要开通了才能用的再照[第 6 章](06-apps.md)加检查。要发消息、做后台任务，看[教程第 3 章](../tutorial/03-queue.md)和[第 5 章](../tutorial/05-outbox.md)；两种多租户的原理放在一起看，见[架构概览](../architecture.md#租户从请求走到库)。
