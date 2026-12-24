---
id: ch05
title: 写 icontact：整理手机号
part: 2
depends_on: []
status: done
touches:
  - templates/profiles/saas-shard/internal/infra/icontact/**
verify:
  - 'test -z "$(gofmt -l templates/profiles/saas-shard)"'
  - 'go vet ./templates/profiles/saas-shard/internal/infra/icontact/'
  - 'go test -race -count=1 ./templates/profiles/saas-shard/internal/infra/icontact/'
---

## 目标

同一个手机号，不管带不带空格、横线、`+86`，都整理成同一个样子。发验证码、注册、登录用的都是整理过的。

## 背景

- 不整理的话，换个写法就成了另一个号，“60 秒只能发一次”“一个号只能注册一家”都能绕过。
- 目标目录 `templates/profiles/saas-shard/internal/infra/icontact/`，现在只有第 1 章写的 `doc.go`。
- 从另一个仓库搬：`git -C /Users/qc/workspace/dhb/drugate show 0.1.x:internal/infra/contact/<文件>`，文件有 `doc.go`、`contact.go`、`contact_test.go`。只读，不要切那个仓库的分支。
- 注释用中文，错误信息用英文、前缀改成 `icontact: `。

## 步骤

- [x] 5.1 搬 `contact.go`：常量 `Mobile = 1`、`Email = 2`（和表里 `contact_type`、`login_name_type` 的取值一样）、`Normalize(contactType int8, raw string) (string, error)`、`IsOverseas`、`ErrInvalid`。整理后的样子：
  - 大陆手机号：11 位数字，以 1 开头，不带区号；
  - 境外手机号：`+` 开头，后面 7 到 15 位数字；
  - 邮箱：小写。
- [x] 5.2 错误里不带原来的号码，免得手机号进日志。
- [x] 5.3 搬测试，用例不减少。

## 不要做

- 不连库、不读配置、不翻译。
- 不判断哪些地区能发短信：在第 7 章。

## 怎么算做完

测试覆盖三种号各自合格和不合格的写法，并检查错误里没有原来的号码。
