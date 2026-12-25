# 3. Log in

[简体中文](03-login.md) | English

In this chapter you log in with the shops from the last chapter, get tokens, and see how they are renewed and how they stop working.

## No login, no entry

The goods API requires a login, so calling it directly returns 401:

```bash
curl -s localhost:8080/goods
# {...,"status":401,...}
```

## Log in

Log in with the code of the shop, the login name and the password. This endpoint follows the OAuth 2.0 format: the request body is a form, not JSON:

```bash
curl -s localhost:8080/oauth/token -d grant_type=password -d tenant_code=GS000001 -d username=13800000001 -d password=password-of-a
# {"access_token":"eyJ...","token_type":"Bearer","expires_in":3600,"refresh_token":"..."}
```

You get a pair of tokens:

| | What it is for | Expires after |
| --- | --- | --- |
| `access_token` | Carried by every API request | 1 hour |
| `refresh_token` | Gets a new pair when the `access_token` has expired | 30 days |

You will log in several more times, so make functions of it, and store the `access_token` of the three shops in variables:

```bash
signin() { curl -s localhost:8080/oauth/token -d grant_type=password -d "tenant_code=$1" -d "username=$2" -d "password=$3"; }
field() { sed "s/.*\"$1\":\"\([^\"]*\)\".*/\1/"; }
A=$(signin GS000001 13800000001 password-of-a | field access_token)
B=$(signin GS000002 13800000002 password-of-b | field access_token)
C=$(signin GS000003 13800000003 password-of-c | field access_token)
```

With a token it works. A has no goods yet:

```bash
curl -s localhost:8080/goods -H "Authorization: Bearer $A"
# {"items":[],"total":0,"page":1,"size":20}
```

When a later chapter returns 401, the hour is most likely over: run the lines `A=`, `B=` and `C=` again.

## What is in a token

The `access_token` is a signed JWT. Its middle part decodes to this:

```text
{"sub":"1","login_name":"13800000001","tenant_id":1,"tenant_code":"GS000001","exp":...}
```

`tenant_id` tells the server which shop is calling. Anyone can read the contents, but nobody can change them: change one character and the signature no longer matches, which returns 401. The secret behind the signature is `OAUTH_SIGNING_SECRET` in `.env`.

## Renew and log out

Exchange a `refresh_token` for a new pair:

```bash
R=$(signin GS000001 13800000001 password-of-a | field refresh_token)
R=$(curl -s localhost:8080/oauth/token -d grant_type=refresh_token -d "refresh_token=$R" | field refresh_token)
```

A `refresh_token` works only once. When it turns up again more than 10 seconds after it was used, it counts as stolen and this whole login becomes void. So when several requests of a frontend find that the token has expired, let only one of them renew it.

To log out, hand back the `refresh_token`; it cannot be renewed after that:

```bash
curl -s localhost:8080/oauth/revoke -d "token=$R"
curl -s localhost:8080/oauth/token -d grant_type=refresh_token -d "refresh_token=$R"
# {"error":"invalid_grant",...,"code":"REFRESH_TOKEN_INVALID",...}
```

Logging out does not affect an `access_token` that has been issued: it works until it expires, so the frontend has to delete both of them.

## Disable a shop

To lock a shop out at once, disable it. There is no command for it yet, so change the shared database directly; a `status` of 2 means disabled:

```bash
sqlite3 runtime/app.db "UPDATE tenant SET status = 2 WHERE tenant_code = 'GS000001'"
curl -s localhost:8080/goods -H "Authorization: Bearer $A"
# {...,"status":403,...,"code":"TENANT_DISABLED",...}
```

Every request checks whether the tenant and the account may be used, so you need not wait for the token to expire. Enable it again when you are done:

```bash
sqlite3 runtime/app.db "UPDATE tenant SET status = 1 WHERE tenant_code = 'GS000001'"
```

Next: [4. Goods: each shop its own](04-goods.en.md)
