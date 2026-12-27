# 7. 员工和角色

简体中文 | [English](07-employees.en.md)

一家商家不会只有一个人。这一章让 A 给店员开账号：店员能管商品、能用开通了的应用，但不能管员工，也不能开通、停用应用。代码一行不用改，项目里都有了：`employees` 管员工，`roles` 管角色。

## 注册人是管理员

注册时除了租户和账号，还建了一个系统角色“管理员”（编码 `admin`）分给这个账号，以及他的员工资料。所以第 2 章注册 A 的人就是 A 的管理员，员工列表里已经有自己：

```bash
curl -s localhost:8080/tenant/employees -H "Authorization: Bearer $A"
# {"items":[{"employee_id":1,"account_id":1,...,"login_name":"13800000001","status":1,"name":"13800000001","mobile":"13800000001",...,"roles":[{"role_id":1,"code":"admin","name":"管理员"}],...}],"total":1,"page":1,"size":20}
```

`name` 是手机号，因为注册时没有带 `name`。`status` 是账号的状态，1 启用，2 停用。

员工和角色的接口在 `/tenant/employees`、`/tenant/roles` 下，连查看都只给管理员。

## 建一个角色

```bash
curl -s localhost:8080/tenant/roles -H "Authorization: Bearer $A" --json '{"code":"clerk","name":"店员"}'
# {"role_id":4,"type":2,"code":"clerk","name":"店员",...}
curl -s localhost:8080/tenant/roles -H "Authorization: Bearer $A"
# {"items":[{"role_id":1,"type":1,"code":"admin","name":"管理员",...},{"role_id":4,"type":2,"code":"clerk","name":"店员",...}]}
```

`type` 是 1 的是系统角色，不能改、不能删；2 是商家自己建的。`code` 只能用小写字母、数字、下划线和横线，一家里不能重复，`admin` 是系统角色专用的。

`role_id` 从 4 开始，因为三家注册时各建了一个管理员角色。员工也一样，下一个是 4。你的 ID 和这里不一样时，把后面命令里的换成自己返回的。

## 建一个员工，分角色

建员工时一起建他的登录账号，登录名和密码由管理员填：

```bash
curl -s localhost:8080/tenant/employees -H "Authorization: Bearer $A" --json '{"login_name":"wang","password":"password-of-wang","name":"小王","position":"收银"}'
# {"employee_id":4,"account_id":4,...,"login_name":"wang","status":1,"name":"小王",...,"position":"收银","roles":[],...}
curl -s -X PUT localhost:8080/tenant/employees/4/roles -H "Authorization: Bearer $A" --json '{"role_ids":[4]}'
# {"employee_id":4,...,"roles":[{"role_id":4,"code":"clerk","name":"店员"}],...}
```

- `login_name` 可以是手机号、邮箱或者自己起的名字，一家里不能重复，别家可以重名。密码至少 8 个字符、最多 72 个字节。
- `mobile`、`email`、`position` 可以不传。手机号和邮箱只是联系方式，登录用的是 `login_name`。
- 改资料用 `PUT /tenant/employees/{id}`，只收 `name`、`mobile`、`email`、`position`，四项整体替换。
- 分角色也是整体替换，`[]` 是全部摘掉。把 `admin`（A 的是 1）分给员工，他也成了管理员。
- 还分给员工的角色删不掉，返回 409 `ROLE_IN_USE`。

员工也按商家分开，B 看不到 A 的员工：

```bash
curl -s localhost:8080/tenant/employees/4 -H "Authorization: Bearer $B"
# {...,"status":404,"detail":"员工不存在",...}
```

## 员工登录

员工用同一个商家编号和自己的登录名、密码登录：

```bash
W=$(signin GS000001 wang password-of-wang | field access_token)
```

A 的商品归整家店，他能看也能建。A 开通了的应用他能看、能用：

```bash
curl -s localhost:8080/goods -H "Authorization: Bearer $W" --json '{"name":"A 的笔记本","price":890}'
# {"goods_id":3,"name":"A 的笔记本",...}
curl -s localhost:8080/tenant/installed-apps -H "Authorization: Bearer $W"
# {"items":[{"code":"customer","name":"客户管理",...,"available":true}]}
curl -s localhost:8080/customers -H "Authorization: Bearer $W"
# {"items":[{"id":1,"name":"王小明",...}],"total":1,"page":1,"size":20}
```

管员工、停用应用都不行：

```bash
curl -s localhost:8080/tenant/employees -H "Authorization: Bearer $W"
# {...,"status":403,"detail":"只有管理员能做这个操作",...,"code":"ADMIN_REQUIRED",...}
curl -s -X POST localhost:8080/tenant/installed-apps/customer/disable -H "Authorization: Bearer $W"
# {...,"status":403,...,"code":"ADMIN_REQUIRED",...}
```

只给管理员的接口是这几类：员工、角色，以及应用的安装、停用、启用。别的接口，登录的账号都能调。

拦住他的是 `roles` 模块的中间件。`internal/module/employees/module.go` 的 `Routes` 里，它挂在登录后面：

```go
r.Use(iscope.Middleware(a.DB))
r.Use(requireLogin) // 写在注册路由前面，本模块的接口都要登录，而且要是管理员
r.Use(requireAdmin)
h.Routes(r)
```

自己的接口只想给管理员时照这样挂，写法见 `go doc ./internal/module/roles`。

## 停用、启用、删除

小王请长假了，先停用他。手里的 token 马上进不来，也登录不了：

```bash
curl -s -X POST localhost:8080/tenant/employees/4/disable -H "Authorization: Bearer $A"
# {"employee_id":4,...,"status":2,...}
curl -s localhost:8080/goods -H "Authorization: Bearer $W"
# {...,"status":403,"detail":"账号已停用",...,"code":"ACCOUNT_DISABLED",...}
signin GS000001 wang password-of-wang
# {"error":"invalid_grant","error_description":"账号已停用","code":"ACCOUNT_DISABLED",...}
```

回来了再启用。停用前的登录不会跟着恢复，要重新登录：

```bash
curl -s -X POST localhost:8080/tenant/employees/4/enable -H "Authorization: Bearer $A"
# {"employee_id":4,...,"status":1,...}
curl -s localhost:8080/goods -H "Authorization: Bearer $W"
# {...,"status":401,"detail":"凭证无效",...}
W=$(signin GS000001 wang password-of-wang | field access_token)
```

停用时他的 `refresh_token` 全部作废，停用前发的 `access_token` 启用后也不认了。

离职了就删掉。员工资料和登录账号一起删：

```bash
curl -s -X DELETE localhost:8080/tenant/employees/4 -H "Authorization: Bearer $A"
# 204，没有响应体
curl -s localhost:8080/goods -H "Authorization: Bearer $W"
# {...,"status":401,"detail":"凭证无效",...}
signin GS000001 wang password-of-wang
# {"error":"invalid_grant",...,"code":"INVALID_CREDENTIALS",...}
```

删掉以后，同一个登录名可以再建。

管理员不能停用、删除自己，也不能改自己的角色，所以一家总有一个能用的管理员：

```bash
curl -s -X POST localhost:8080/tenant/employees/1/disable -H "Authorization: Bearer $A"
# {...,"status":409,"detail":"不能停用、删除自己的账号或改自己的角色",...,"code":"CANNOT_CHANGE_SELF",...}
```

## 现在做不到的

- **自定义角色还不控制任何接口**。起作用的只有系统角色 `admin`：没分角色的员工和“店员”能做的事一样。要按角色控制，在自己的模块里查账号分了哪些角色（`roles.NewUsecase`），再决定放不放行。
- **员工不能改密码**，也没有重置密码：密码只在建员工时给，忘了只能删掉再建。注册人的密码同样改不了。

下一章：[8. 加一个业务库](08-database.md)
