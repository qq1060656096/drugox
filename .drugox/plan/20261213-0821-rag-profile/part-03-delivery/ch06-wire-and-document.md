---
id: ch06
title: 装配应用、入口和本地开发环境
part: 3
depends_on: [ch01, ch02, ch03, ch04, ch05]
status: completed
touches:
  - profiles/rag/internal/module/rag/module*.go
  - profiles/rag/internal/module/rag/entry/**
  - profiles/rag/internal/module/rag/translations/**
  - profiles/rag/cmd/app/main.go
  - profiles/rag/cmd/app/main_test.go
  - profiles/rag/config/config.yaml
  - profiles/rag/.env.example
  - profiles/rag/docker-compose.yml
  - profiles/rag/Makefile
  - profiles/rag/profile.yaml
  - profiles/rag/AGENTS.md
  - profiles/rag/README.md
  - profiles/rag/README.en.md
  - profiles/doc.go
  - profiles/README.md
  - profiles/README.en.md
  - cmd/drugox/README.md
  - cmd/drugox/README.en.md
verify:
  - go test -count=1 ./profiles ./profiles/rag/... ./cmd/drugox/...
  - docker compose --env-file profiles/rag/.env.example -f profiles/rag/docker-compose.yml config --quiet
---

## 目标
用户可以从新生成项目的 README 准备模型与数据库，用 CLI 导入，用 HTTP 单独检索或提问。默认不向公网暴露推理与存储服务。

## 背景
参照 `profiles/standard/cmd/app/main.go` 的注册方式，`profiles/standard/internal/module/article` 的 Boot/Routes/Commands 装配，以及 `profiles/standard/Makefile` 的 migrate、test-integration 等目标。保持 `profiles/lite` 的 `hello` 样板独立。

## 步骤
- [x] 6.1 在 `cmd/app` 空导入 `mdb/postgres`，注册 `hello.Module()`、`rag.Module()` 和 `migrations.FS`；在模块 Boot 校验配置并构造 pgstore、Ollama 和用例。`rag import --source <key> <file>` 只读本地 `.md`/`.txt`；新增 `POST /rag/search` 和 `/rag/ask`，只接受问题，不接受服务器文件路径或模型地址。Search 成功返回 hits；Ask 返回 `grounded`、`answer`、`citations`；无依据时翻译提示并返回空引用，故障不伪装成无依据。遵循现有 mhttpx/mvalid/mlang 的业务错误、输入验证和语言协商，补齐翻译及 entry 测试。普通错误或日志不包含资料全文。
- [x] 6.2 提供开发 Compose（固定验证过的镜像版本，PG 镜像含 pgvector）和命令：准备本地模型、迁移、启动、仅运行单测、运行集成测试。区分 Compose 内服务名与宿主机 `localhost`；持久卷分别保存模型及数据库。模型拉取必须由使用者显式触发，不在 build、生成或单元测试时下载。`.env.example` 指定实际验证的中文嵌入模型（例如 1024 维 `bge-m3`，必须与迁移一致）、本地问答模型及资源要求；更换嵌入空间需重新导入，调阈值需用自己的样本。不要要求 Redis 或队列。
- [x] 6.3 两份模板 README 含同一份从零示例：生成项目、准备两种模型、迁移、导入手册、单独查片段、问答及未命中、同来源更新、停止服务（保留卷）。`profile.yaml` notes 的命令真实可用。更新 profiles 双语总览及 `profiles/doc.go` 的五档清单；修正直接影响本版本使用的过时分支提示。CLI 中英文 README 指向对应模板指南。仓库内相对链接在各自文档阅读环境可访问；生成项目本身的指南不能依赖仓库外的相对路径。

## 不要做
不增加根 CLI 的 RAG 子命令；业务入口属于生成的应用。不实现 HTTP 上传、远程 URL 导入、大模型自动下载或认证平台。不以变量替代 `mlang.T` 的英文原文字面量。

## 怎么算做完
`verify` 确认模板和已有 CLI 单测不需真实 DB/Ollama，Compose 配置可解析。手工核对两种语言的命令、默认模型、端口和错误说明一致。真实执行链路由下一章验收。

## 执行结果
宿主机运行业务应用；Compose 管理数据库，可选 models 服务单独启用。两个 Compose 服务的配置解析通过；实际模型验收使用宿主机 Ollama。中英文指南与 CLI 入口已同步。
