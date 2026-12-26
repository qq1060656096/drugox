---
id: ch08
title: 给 SaaS 教程加一章员工和角色
part: 4
depends_on: [ch05, ch06]
status: done
touches:
  - docs/saas/**
  - docs/README.md
  - docs/guides/deploy.md
  - README.md
  - README.en.md
verify:
  - go test ./docs/
---

## 目标

`docs/saas/`（从零做一个 SaaS）多一章“员工和角色”，中英文各一份，读者照着能做出结果。

## 背景

- 现在八章：`01-run`、`02-register`、`03-login`、`04-goods`、`05-module`、`06-apps`、`07-database`、`08-ship`，每章中文 `.md` 加英文 `.en.md`，目录页是 `README.md`／`README.en.md`。
- 这套教程从安装开始，读者不用看别的文档：命令、代码、输出都要写全，不让读者去照项目的 README 做。后一章接着前一章。
- 新章接在“开通应用”后面，是**第 7 章 `07-employees`**：那时读者已经会管商品、开通过应用，能看出员工能做什么、不能做什么。原第 7、8 章（`07-database`、`08-ship`）改成第 8、9 章。第 6 章（开通应用）里开通、启停现在要管理员的 token（注册人就是），正文里说一句。
- 改章节号要改的链接：`docs/saas/` 内部的上一章、下一章和交叉引用；`docs/README.md`、`README.md`、`README.en.md` 里指向某一章的链接；`docs/guides/deploy.md` 里指向数据库那一章的链接。用 `grep -rn "0[78]-\(database\|ship\)" docs README*.md` 找全。
- `docs/README.md` 和根目录 `README.md` 内容一一对应，改一份同步另一份和 `README.en.md`。
- 文件标题下第一行是中英切换链接；英文版里链接到英文版。

### 这一章讲什么

1. 注册人是管理员：登录后看员工列表，看到自己。
2. 建一个自定义角色。
3. 建一个员工，给他分角色。
4. 员工登录：能管商品、能看开通了的应用；调员工接口、开通应用得 403。
5. 停用、启用、删除。
6. 说清楚现在的边界：自定义角色还不控制任何接口；员工不能改密码。

接口：`GET|POST /tenant/roles`、`GET|PUT|DELETE /tenant/roles/{id}`、`GET|POST /tenant/employees`、`GET|PUT|DELETE /tenant/employees/{id}`、`POST /tenant/employees/{id}/disable|enable`、`PUT /tenant/employees/{id}/roles`。

## 步骤

- [x] 8.1 原第 7、8 章改名、改号，写 `07-employees.md`
- [x] 8.2 写 `07-employees.en.md`，和中文一一对应
- [x] 8.3 改目录页、首页、部署文档里的链接；第 2 章里注册请求可以带 `name`，提一句
- [x] 8.4 从第 1 章起整个跑一遍中文版（生成项目时用本仓库的代码），所有输出按实际结果写。跑不了的步骤写明原因

## 不要做

- 不改 `docs/tutorial/`、`docs/grow/`。
- 不改功能代码。

## 怎么算做完

`go test ./docs/` 检查链接、锚点、中英文两份的对应。命令和输出是否对，靠 8.4 实跑。
