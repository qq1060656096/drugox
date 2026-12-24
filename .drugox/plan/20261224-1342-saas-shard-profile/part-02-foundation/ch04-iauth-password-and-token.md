---
id: ch04
title: 写 iauth：密码和 token
part: 2
depends_on: []
status: done
touches:
  - templates/profiles/saas-shard/internal/infra/iauth/**
  - go.mod
  - go.sum
verify:
  - 'test -z "$(gofmt -l templates/profiles/saas-shard)"'
  - 'go vet ./templates/profiles/saas-shard/internal/infra/iauth/'
  - 'go test -race -count=1 ./templates/profiles/saas-shard/internal/infra/iauth/'
  - 'go mod verify'
  - 'go build ./...'
---

## 目标

有一个只做计算的包：算和验密码、签和验 access token、生成 refresh token。登录、注册、鉴权都用它。

## 背景

- 目标目录 `templates/profiles/saas-shard/internal/infra/iauth/`，现在只有第 1 章写的 `doc.go`。
- 从另一个仓库搬：`git -C /Users/qc/workspace/dhb/drugate show 0.1.x:internal/infra/auth/<文件>`，文件有 `doc.go`、`password.go`、`refresh.go`、`token.go` 和各自的测试。只读，不要切那个仓库的分支。
- profile 的代码在 drugox 自己的 Go module 里编译，所以新的依赖加进仓库根目录的 `go.mod`。现在根 `go.mod` 里没有 `golang-jwt`，`golang.org/x/crypto` 是间接依赖。
- 包名以 `i` 开头是仓库的规矩（`AGENTS.md`）。注释用中文，错误信息用英文、前缀改成 `iauth: `。

## 步骤

- [x] 4.1 加依赖 `github.com/golang-jwt/jwt/v5`；`golang.org/x/crypto` 变成直接依赖。写完代码后执行 `go mod tidy`，确认只多了这两处。
- [x] 4.2 `password.go`：`HashPassword`（bcrypt 默认强度）、`CheckPassword`（超过 72 个字节直接不对）、`PasswordProblem`（至少 8 个字符，最多 72 个字节）。
- [x] 4.3 `token.go`：`Claims`、`TokenSigner`、`NewTokenSigner`（密钥至少 32 个字节）、`Sign`、`Verify`、`ErrTokenInvalid`、`ErrTokenExpired`。只认 HS256；现在的时间由调用方传，不取系统时间。
- [x] 4.4 `refresh.go`：`NewRefreshToken`（32 个随机字节，返回原文和哈希）、`HashRefreshToken`（SHA-256，十六进制小写）。
- [x] 4.5 搬测试，用例不减少。至少有：换了算法的、`none` 的、改过内容的、少一项的 token 都不认；刚好到过期时间算过期。

## 不要做

- 不连库、不读配置、不翻译。
- 不放鉴权中间件：在第 13 章。
- 不加别的签名算法，不做换密钥。

## 怎么算做完

- 测试：密码、两种 token 的规则都对。
- `go mod verify`、`go build ./...`：依赖加对了，整个仓库还能编译。
