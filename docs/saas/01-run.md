# 1. 把项目跑起来

简体中文 | [English](01-run.en.md)

这一章安装 drugox，生成项目，把服务启动起来，再看看里面有什么。

## 生成项目

在终端一里安装命令行，生成项目：

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@0.4.x
drugox new shop --profile saas
cd shop
```

接着准备环境变量，建表：

```bash
cp .env.example .env
make init
```

`.env` 不能省：签 token 用的密钥 `OAUTH_SIGNING_SECRET` 在里面，没有它，应用的每条命令都会失败。

## 启动

还在终端一：

```bash
go run ./cmd/app serve
```

打开终端二，进到 `shop/`，看服务在不在：

```bash
curl -s localhost:8080/healthz
# {"status":"ok","checks":{}}
```

以后改了代码或配置，在终端一按 Ctrl+C，再运行一次 `go run ./cmd/app serve`。想自动重启，用 `make run`。

## 三个库

`make init` 建好了三个 SQLite 文件，一个公共库、两个业务库：

```bash
ls runtime/*.db
# runtime/app.db
# runtime/shop_biz_01.db
# runtime/shop_biz_02.db
```

库写在 `config/config.yaml` 的 `database` 段，表写在 `migrations/`。一个目录对应一种库：

| 目录 | 在哪些库里执行 | 有哪些表 |
| --- | --- | --- |
| `migrations/default/` | 公共库 | 租户、账号、员工和角色、验证码、refresh token、应用和开通记录 |
| `migrations/business/` | 每个业务库各执行一遍 | 商品 |

## 八个模块

`internal/module/` 下一个目录是一个模块，管一件事：

| 模块 | 管什么 | 接口 | 数据在哪 |
| --- | --- | --- | --- |
| `verification` | 发验证码 | `POST /public/sms/send-code` | 公共库 |
| `account` | 账号和密码 | 没有，给别的模块用 | 公共库 |
| `tenants` | 注册，登记业务库 | `POST /public/tenant/register` | 公共库 |
| `oauth` | 登录、续期、退出，检查 token | `POST /oauth/token`、`POST /oauth/revoke` | 公共库 |
| `roles` | 角色，以及哪个账号分了哪些 | `/tenant/roles` | 公共库 |
| `employees` | 员工和他们的登录账号 | `/tenant/employees` | 公共库 |
| `apps` | 应用，以及哪家租户开通了哪个 | `/tenant/app-store`、`/tenant/installed-apps` | 公共库 |
| `goods` | 商品 | `/goods` 的增删改查 | 业务库 |

它们在 `cmd/app/main.go` 里注册，程序从那里启动。模块共用的代码在 `internal/infra/`，如 `idb` 选业务库，`iauth` 签发和检查 token。

`apps` 在[第 6 章](06-apps.md)用到：把自己写的模块做成开通了才能用的应用。`roles` 和 `employees` 在[第 7 章](07-employees.md)用到：给店员开账号。

下一章：[2. 商家注册](02-register.md)
