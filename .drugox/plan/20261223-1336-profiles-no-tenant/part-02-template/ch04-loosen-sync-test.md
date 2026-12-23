---
id: ch04
title: 对照测试暂时放宽 saas 的模块
part: 2
depends_on: []
status: done
touches:
  - templates/profiles_test.go
verify:
  - test -z "$(gofmt -l templates/profiles_test.go)"
  - go vet ./templates/
  - go test -count=1 ./templates/
  - grep -q 'ch12' templates/profiles_test.go
---

## 目标

`templates` 包的对照测试 `TestProfilesInSync` 支持按目录写例外，并且暂时允许 `saas` 的 `internal/module/` 整个目录和别的 profile 不同。这样第 6、7 章改非 saas 的模块时，不用每改一个文件就动这份名单。第 12 章会把目录条目收紧成文件名单。

## 背景

- `templates/profiles_test.go`：
  - `allProfiles`：所有 profile 的名字。
  - `different`：路径 → 允许和别处不同的 profile。现在 saas 在模块里只列了三个文件：`internal/module/{book,lending,notice}/data/data.go`。
  - `only`：只有部分 profile 有的文件。
  - `TestProfilesInSync` 的规则：同一个路径的文件在各 profile 和样板里一字不差；模块和迁移以外的文件每个 profile 都要有；同一个模块在各 profile 里文件一样多；名单里过时的条目也算失败。
- 接下来 `lite`、`queue`、`standard`、`standard-queue` 的图书模块会去掉租户代码，`saas` 的保持不变，两边会在很多文件上不同（数据层、组装、入口、测试），文件数也可能不同。
- 这一章和第 3 章同时做，互不相干：第 3 章只加新文件，不碰这个测试。

## 步骤

- [x] 4.1 让 `different` 和 `only` 的键可以是以 `/` 结尾的目录：目录下的所有文件都算列在名单上。“过时条目”的检查对目录条目改成：目录下至少有一个文件确实不同（或确实只有名单上的 profile 有），否则失败。
- [x] 4.2 “同一个模块在各 profile 里文件一样多”的规则对目录条目里列出的 profile 不检查。
- [x] 4.3 把 saas 的三个 `data.go` 条目换成一条 `"internal/module/": {"saas"}`，上面写注释：`// TODO(ch12)：暂时整目录放宽，第 12 章收紧成文件名单`。
- [ ] 4.4 临时验证规则有效（验证完改回去）：改坏 `lite` 的一个公共文件，测试应失败；改 `saas` 的一个模块文件，测试应通过。

## 不要做

- 不要改任何 profile 里的文件（验证时改的要还原）。
- 不要放宽模块以外的文件。
- 不要删 `TestProfilesHaveNoBusinessConditions`。

## 怎么算做完

- `go test ./templates/` 通过。
- 文件里有 `ch12` 的标记，提醒后面收紧。
