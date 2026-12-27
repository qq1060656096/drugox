# 7. Employees and roles

[简体中文](07-employees.md) | English

A shop is rarely run by one person. In this chapter A gives a clerk an account: the clerk manages goods and uses the apps the shop has opened, but cannot manage employees, or open and disable apps. Not a line of code changes, the project has it all: `employees` manages the employees and `roles` the roles.

## Whoever signs up is the administrator

Besides the tenant and the account, sign-up creates a system role, the administrator (code `admin`), gives it to that account, and creates the employee record of that person. So whoever signed up A in chapter 2 is the administrator of A, and is already in the list of employees:

```bash
curl -s localhost:8080/tenant/employees -H "Authorization: Bearer $A"
# {"items":[{"employee_id":1,"account_id":1,...,"login_name":"13800000001","status":1,"name":"13800000001","mobile":"13800000001",...,"roles":[{"role_id":1,"code":"admin",...}],...}],"total":1,"page":1,"size":20}
```

`name` is the mobile number, because the sign-up did not send a `name`. `status` is that of the account: 1 enabled, 2 disabled. The name of a system role follows the language of the request, and this project defaults to Chinese.

The APIs of employees and roles are under `/tenant/employees` and `/tenant/roles`, and only an administrator can call them, even to read.

## Create a role

```bash
curl -s localhost:8080/tenant/roles -H "Authorization: Bearer $A" --json '{"code":"clerk","name":"Clerk"}'
# {"role_id":4,"type":2,"code":"clerk","name":"Clerk",...}
curl -s localhost:8080/tenant/roles -H "Authorization: Bearer $A"
# {"items":[{"role_id":1,"type":1,"code":"admin",...},{"role_id":4,"type":2,"code":"clerk","name":"Clerk",...}]}
```

A role with `type` 1 is a system role, which cannot be changed or deleted; 2 is one the shop made itself. `code` can only contain lowercase letters, digits, underscores and hyphens, must be unique within a shop, and `admin` is reserved for the system role.

`role_id` starts at 4 because each of the three sign-ups created an administrator role. The same goes for employees, the next one is 4. If your IDs differ from these, use the ones you got back in the commands below.

## Create an employee and give them a role

Creating an employee creates the account they log in with too; the administrator fills in the login name and the password:

```bash
curl -s localhost:8080/tenant/employees -H "Authorization: Bearer $A" --json '{"login_name":"wang","password":"password-of-wang","name":"Wang","position":"Cashier"}'
# {"employee_id":4,"account_id":4,...,"login_name":"wang","status":1,"name":"Wang",...,"position":"Cashier","roles":[],...}
curl -s -X PUT localhost:8080/tenant/employees/4/roles -H "Authorization: Bearer $A" --json '{"role_ids":[4]}'
# {"employee_id":4,...,"roles":[{"role_id":4,"code":"clerk","name":"Clerk"}],...}
```

- `login_name` can be a mobile number, an email address or a name you make up. It must be unique within a shop; other shops can use the same one. The password has at least 8 characters and at most 72 bytes.
- `mobile`, `email` and `position` can be left out. The mobile number and the email address are only contact details; `login_name` is what logs in.
- To change the details use `PUT /tenant/employees/{id}`, which takes only `name`, `mobile`, `email` and `position` and replaces all four.
- Giving roles replaces all of them too, and `[]` takes them all away. Give `admin` (1 for A) to an employee and they are an administrator as well.
- A role that employees still have cannot be deleted: that returns 409 `ROLE_IN_USE`.

Employees are separated by shop too, B cannot see the employee of A:

```bash
curl -s localhost:8080/tenant/employees/4 -H "Authorization: Bearer $B"
# {...,"status":404,...}
```

## The employee logs in

An employee logs in with the code of the shop and their own login name and password:

```bash
W=$(signin GS000001 wang password-of-wang | field access_token)
```

The goods of A belong to the whole shop, so the employee sees them and can add to them. They can also see and use the apps A has opened:

```bash
curl -s localhost:8080/goods -H "Authorization: Bearer $W" --json '{"name":"Notebook of A","price":890}'
# {"goods_id":3,"name":"Notebook of A",...}
curl -s localhost:8080/tenant/installed-apps -H "Authorization: Bearer $W"
# {"items":[{"code":"customer","name":"Customers",...,"available":true}]}
curl -s localhost:8080/customers -H "Authorization: Bearer $W"
# {"items":[{"id":1,"name":"Alice",...}],"total":1,"page":1,"size":20}
```

Managing employees or disabling apps is another matter:

```bash
curl -s localhost:8080/tenant/employees -H "Authorization: Bearer $W"
# {...,"status":403,...,"code":"ADMIN_REQUIRED",...}
curl -s -X POST localhost:8080/tenant/installed-apps/customer/disable -H "Authorization: Bearer $W"
# {...,"status":403,...,"code":"ADMIN_REQUIRED",...}
```

Only administrators can use these: employees, roles, and installing, disabling and enabling apps. Any account that has logged in can call the other APIs.

What stops the employee is a middleware of the module `roles`. In `Routes` of `internal/module/employees/module.go` it comes after the login:

```go
r.Use(iscope.Middleware(a.DB))
r.Use(requireLogin) // before the routes are registered: every API of this module needs a login, and an administrator
r.Use(requireAdmin)
h.Routes(r)
```

To keep an API of your own to administrators, do the same, see `go doc ./internal/module/roles`.

## Disable, enable, delete

Wang is away for a long while, so disable the account. The token Wang holds stops working at once, and logging in fails:

```bash
curl -s -X POST localhost:8080/tenant/employees/4/disable -H "Authorization: Bearer $A"
# {"employee_id":4,...,"status":2,...}
curl -s localhost:8080/goods -H "Authorization: Bearer $W"
# {...,"status":403,...,"code":"ACCOUNT_DISABLED",...}
signin GS000001 wang password-of-wang
# {"error":"invalid_grant",...,"code":"ACCOUNT_DISABLED",...}
```

Enable it again when Wang is back. Logins from before the account was disabled do not come back, so Wang logs in again:

```bash
curl -s -X POST localhost:8080/tenant/employees/4/enable -H "Authorization: Bearer $A"
# {"employee_id":4,...,"status":1,...}
curl -s localhost:8080/goods -H "Authorization: Bearer $W"
# {...,"status":401,...}
W=$(signin GS000001 wang password-of-wang | field access_token)
```

Disabling voids every `refresh_token` of the employee, and an `access_token` issued before that is refused after enabling too.

When someone leaves, delete them. The employee record and the account go together:

```bash
curl -s -X DELETE localhost:8080/tenant/employees/4 -H "Authorization: Bearer $A"
# 204, without a response body
curl -s localhost:8080/goods -H "Authorization: Bearer $W"
# {...,"status":401,...}
signin GS000001 wang password-of-wang
# {"error":"invalid_grant",...,"code":"INVALID_CREDENTIALS",...}
```

Afterwards the same login name can be used again.

An administrator cannot disable or delete themselves, nor change their own roles, so a shop always has a working administrator:

```bash
curl -s -X POST localhost:8080/tenant/employees/1/disable -H "Authorization: Bearer $A"
# {...,"status":409,...,"code":"CANNOT_CHANGE_SELF",...}
```

## What it cannot do yet

- **Custom roles do not control any API yet.** Only the system role `admin` does anything: an employee without a role can do the same as a clerk. To decide by role, look up the roles of the account in your own module (`roles.NewUsecase`) and let the request through or not.
- **Employees cannot change their password**, and there is no reset: the password is only set when the employee is created, and if it is forgotten you delete the employee and create it again. The one who signed up cannot change their password either.

Next: [8. Add a business database](08-database.en.md)
