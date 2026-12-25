# 3. 登录

简体中文 | [English](03-login.en.md)

这一章用上一章注册的商家登录，拿到 token，再看它怎么续期、怎么失效。

## 没登录进不来

商品接口要登录才能用，直接调返回 401：

```bash
curl -s localhost:8080/goods
# {...,"status":401,"detail":"需要身份认证",...}
```

## 登录

用商家编号、登录名和密码登录。这个接口按 OAuth 2.0 的格式，请求体是表单，不是 JSON：

```bash
curl -s localhost:8080/oauth/token -d grant_type=password -d tenant_code=GS000001 -d username=13800000001 -d password=password-of-a
# {"access_token":"eyJ...","token_type":"Bearer","expires_in":3600,"refresh_token":"..."}
```

拿到的是一对 token：

| | 做什么用 | 多久过期 |
| --- | --- | --- |
| `access_token` | 调接口时带着它 | 1 小时 |
| `refresh_token` | `access_token` 过期后，用它换新的一对 | 30 天 |

后面要多次登录，写成函数，再把三家的 `access_token` 存进变量：

```bash
signin() { curl -s localhost:8080/oauth/token -d grant_type=password -d "tenant_code=$1" -d "username=$2" -d "password=$3"; }
field() { sed "s/.*\"$1\":\"\([^\"]*\)\".*/\1/"; }
A=$(signin GS000001 13800000001 password-of-a | field access_token)
B=$(signin GS000002 13800000002 password-of-b | field access_token)
C=$(signin GS000003 13800000003 password-of-c | field access_token)
```

带上 token 就能用了，A 还没有商品：

```bash
curl -s localhost:8080/goods -H "Authorization: Bearer $A"
# {"items":[],"total":0,"page":1,"size":20}
```

后面的章里返回 401 时，多半是过了 1 小时，把 `A=`、`B=`、`C=` 这几行再执行一次。

## token 里有什么

`access_token` 是签了名的 JWT，中间一段解码出来是这样：

```text
{"sub":"1","login_name":"13800000001","tenant_id":1,"tenant_code":"GS000001","exp":...}
```

服务端从 `tenant_id` 知道是哪一家。谁都能看到里面的内容，但是改不了：改了一个字，签名就对不上，返回 401。签名用的密钥就是 `.env` 里的 `OAUTH_SIGNING_SECRET`。

## 续期和退出

用 `refresh_token` 换新的一对：

```bash
R=$(signin GS000001 13800000001 password-of-a | field refresh_token)
R=$(curl -s localhost:8080/oauth/token -d grant_type=refresh_token -d "refresh_token=$R" | field refresh_token)
```

一个 `refresh_token` 只能用一次。用掉超过 10 秒又被拿来用，会当成被偷了，这次登录整个作废。所以前端几个请求同时发现 token 过期时，只让一个去续期。

退出就是交回 `refresh_token`，之后不能再续期：

```bash
curl -s localhost:8080/oauth/revoke -d "token=$R"
curl -s localhost:8080/oauth/token -d grant_type=refresh_token -d "refresh_token=$R"
# {"error":"invalid_grant",...,"code":"REFRESH_TOKEN_INVALID",...}
```

退出不影响已经发出的 `access_token`，它到过期前还能用，前端退出时要把两个都删掉。

## 停用一家

要让一家马上进不来，把它停用。现在没有命令，直接改公共库，`status` 是 2 表示停用：

```bash
sqlite3 runtime/app.db "UPDATE tenant SET status = 2 WHERE tenant_code = 'GS000001'"
curl -s localhost:8080/goods -H "Authorization: Bearer $A"
# {...,"status":403,"detail":"租户已停用",...,"code":"TENANT_DISABLED",...}
```

每个请求都会查一次租户和账号能不能用，所以不用等 token 过期。看完恢复它：

```bash
sqlite3 runtime/app.db "UPDATE tenant SET status = 1 WHERE tenant_code = 'GS000001'"
```

下一章：[4. 商品：各管各的](04-goods.md)
