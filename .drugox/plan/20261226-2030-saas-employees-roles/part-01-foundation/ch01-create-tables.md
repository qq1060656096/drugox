---
id: ch01
title: 建角色和员工的三张表
part: 1
depends_on: []
status: done
touches:
  - templates/profiles/saas/migrations/default/000007_*_create_tenant_role.roles.*.sql
  - templates/profiles/saas/migrations/default/000008_*_create_tenant_employee.employees.*.sql
  - templates/profiles/saas/migrations/schema_test.go
  - cmd/drugox/internal/cli/new_test.go
verify:
  - go test ./templates/profiles/saas/migrations/
  - go test -run 'TestNewSaaS' ./cmd/drugox/internal/cli/
---

## 目标

`saas` 项目的公共库多三张表：`tenant_role`（租户的角色）、`tenant_account_role`（账号分了哪些角色）、`tenant_employee`（员工资料）。这一章只建表，不写 Go 业务代码。

## 背景

- 迁移在 `templates/profiles/saas/migrations/default/`，文件名是 `<序号>_<日期>_<名字>.<模块>.<驱动>.sql`，现在到 `000006_20261226_create_app.apps.*.sql`。驱动有 `mysql`、`postgres`、`sqlite`、`sqlserver`、`oracle`，每个迁移五份。日期用执行当天。
- 写法照 `000003_20261224_create_tenant_account.account.*.sql`（软删两列和约束、各库的类型）和 `000006_20261226_create_app.apps.*.sql`（Oracle 的空串处理）。要点：
  - 文件开头两三行中文注释说是哪个模块的表。
  - 不建外键，引用关系写在注释里。
  - 时间列：MySQL `DATETIME(6)`，PostgreSQL `TIMESTAMPTZ(6)`，SQL Server `DATETIMEOFFSET(6)`，Oracle `TIMESTAMP(6) WITH TIME ZONE`，SQLite `DATETIME`。
  - 文字列：SQL Server 用 `NVARCHAR`，Oracle 用 `VARCHAR2(n CHAR)`，SQLite 用 `TEXT`。
  - **Oracle 把空串存成 NULL**：默认值是空串的列在 Oracle 上写 `DEFAULT ''` 且允许 NULL。
  - Oracle 名字不加引号。
  - 索引名在一个库里不能重名（PostgreSQL、SQLite、Oracle）。已有的 `idx_tenant`、`idx_app` 之类要先在别的迁移里搜一下，新索引名带表名前缀，如 `idx_tenant_role_*`。

### 三张表

`tenant_role`，列和含义照下面的 MySQL 结构（提出人给的），其余四种数据库换成对应类型：

```sql
CREATE TABLE tenant_role (
  role_id     BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '角色 id',
  tenant_id   BIGINT UNSIGNED NOT NULL                COMMENT '租户 id，对应 tenant.tenant_id',
  type        TINYINT         NOT NULL                COMMENT '类型：1 系统角色，2 自定义角色，3 应用角色（开通应用时照 app_role 建的，租户不能改、不能删）',
  audience    TINYINT         NOT NULL                COMMENT '给谁用：1 内部，只能分给内部账号；2 外部，只能分给外部账号；取值和 tenant_account.account_type 一样；系统角色、自定义角色都是 1；应用角色照 app_role.audience 填；定了不改',
  app_id      BIGINT UNSIGNED NOT NULL DEFAULT 0      COMMENT '哪个应用带的，对应 app.app_id；只有应用角色才填，其余是 0；一个角色只归一个应用，别的应用要用它，就把自己的权限点勾进它在 app_role_permission 里的那一份',
  code        VARCHAR(128)    NOT NULL                COMMENT '编码，同一个租户、同一种「给谁用」内不重复；系统角色是 admin；应用角色是「应用编码.角色编码」，如 shop.customer，点后面那一段加上 app_id 就能在 app_role 里找到应用上定的那个角色；自定义角色的不能带点',
  name        VARCHAR(64)     NOT NULL DEFAULT ''     COMMENT '名字，给人看的，如 客服；应用角色不填，显示时取 app_role 的名字',
  created_at  DATETIME(6)     NOT NULL                COMMENT '创建时间',
  updated_at  DATETIME(6)     NOT NULL                COMMENT '最近修改时间',
  PRIMARY KEY (role_id),
  UNIQUE KEY uk_tenant_audience_code (tenant_id, audience, code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='租户的角色：系统角色、租户自己建的、开通应用时照应用自带的角色建的，都在这里；内部角色和外部角色靠 audience 分开';
```

注释里提到的 `app_role`、权限点这个项目还没有，注释照留，在文件开头说明“应用角色和权限点还没做”。系统角色的 `name` 存空串。

`tenant_account_role`（和上面同一个迁移文件）：

| 列 | 类型 | 说明 |
|---|---|---|
| `tenant_id` | 同 `tenant.tenant_id` | |
| `account_id` | 同 `tenant_account.account_id` | |
| `role_id` | 同 `tenant_role.role_id` | |
| `created_at` | 时间 | |

主键 `(account_id, role_id)`；索引 `(tenant_id)`、`(role_id)`。取消分配是删行，没有软删列。

`tenant_employee`：

| 列 | 类型 | 说明 |
|---|---|---|
| `employee_id` | 自增主键 | |
| `tenant_id` | | |
| `account_id` | 非空 | 他登录用的账号，一个账号只对一个员工 |
| `name` | 64 字符，非空 | 姓名 |
| `mobile` | 32 字符，默认空串 | 手机号，整理过的；只是联系方式 |
| `email` | 128 字符，默认空串 | 邮箱，小写；只是联系方式 |
| `position` | 128 字符，默认空串 | 职务 |
| `created_at`、`updated_at` | 时间 | |
| `is_del` | 同 `tenant_account.is_del`，默认 0 | 删的时候写自己的 `employee_id` |
| `deleted_at` | 时间，可空 | 和 `is_del` 一起改 |

唯一键 `(account_id, is_del)`；索引 `(tenant_id, is_del)`；约束 `ck_tenant_employee_deleted`，写法照 `ck_tenant_account_deleted`（有 CHECK 的库都加）。`position` 在某些库里是关键字，建表时在五种库上都要能过；过不了就报告给提出人，不要自己改列名。

### 测试

- `templates/profiles/saas/migrations/schema_test.go`：`TestTables` 往每张表写一行再读回来，并检查默认值。给三张新表各加一项；照 `TestAppUnique`、`TestAccountDeletedCheck` 加：角色编码同租户同 `audience` 不重复、换租户可以重复；同一账号同一角色只记一次；员工的 `is_del` 和 `deleted_at` 要一起改；一个账号只对一个没删的员工。
- `cmd/drugox/internal/cli/new_test.go` 的 `TestNewSaaS` 里 `checkMigrations` 按顺序断言公共库的迁移模块名：在 `"apps"` 后面加 `"roles", "employees"`。上面的注释“公共库六个迁移”改成八个。这个文件里别的断言（模块名单）这一章不动。

## 步骤

- [x] 1.1 写 `000007_<日期>_create_tenant_role.roles.<驱动>.sql` 五份
- [x] 1.2 写 `000008_<日期>_create_tenant_employee.employees.<驱动>.sql` 五份
- [x] 1.3 补 `schema_test.go` 和 `new_test.go`

## 不要做

- 不改已有的 000001～000006。
- 不建权限点、资源、`app_role` 之类的表。
- 不建 `internal/module/roles`、`internal/module/employees` 目录（第 3、4 章）。

## 怎么算做完

第一条命令在 SQLite 上执行两个分组的迁移并读写新表，还检查迁移文件名、序号和语句（`mmigrate.Check`）。第二条确认生成的项目里迁移清单对。
另外四种数据库在第 7 章统一跑；手边有现成的测试库时可以现在就跑：`IDB_TEST_MYSQL_DSN=... go test -tags drugox_mysql ./templates/profiles/saas/migrations/`。
