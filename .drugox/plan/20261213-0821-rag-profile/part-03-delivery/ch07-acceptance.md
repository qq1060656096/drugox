---
id: ch07
title: 验收生成项目与真实检索
part: 3
depends_on: [ch06]
status: completed
touches:
  - cmd/drugox/internal/cli/module_new_test.go
  - profiles/rag/cmd/app/main_integration_test.go
  - profiles/rag/cmd/app/main_model_test.go
  - profiles/rag/cmd/app/testdata/**
verify:
  - go test -count=1 ./...
  - go test -tags e2e -count=1 -timeout 15m -run '^TestE2E$/^rag$' ./cmd/drugox
  - 'test -n "$DRUGOX_TEST_POSTGRES_DSN" && go test -v -tags integration -count=1 ./profiles/rag/internal/module/rag/data/pgstore ./profiles/rag/cmd/app'
  - 'test -n "$DRUGOX_TEST_POSTGRES_DSN" && test -n "$DRUGOX_TEST_OLLAMA_URL" && go test -v -tags ragmodel -count=1 -timeout 10m ./profiles/rag/cmd/app'
---

## 目标
验收的是用户能生成和使用的项目，而不只是仓库内的模板。脚手架、真实数据库的确定性回归、真实模型的冒烟要分开报告。

## 背景
`cmd/drugox/e2e_test.go:29` 已动态遍历模板、生成项目、编译、执行 go vet 和测试，再生成及注册 `order_item`；复用这个测试，不另写并行的脚手架。`profiles/standard/cmd/app/main_integration_test.go` 演示用项目配置、临时数据库、真实应用命令执行迁移。不要在模板测试导入仓库的非公开 `internal` 测试工具，生成后的独立项目也必须能编译。

## 步骤
- [x] 7.1 添加 `module new` 的 `rag` 回归：读取生成的 `.drugox.yaml`，无须指定模板，生成的是 `hello` 的派生模块，不复制 RAG 或它的迁移。执行真正的 `TestE2E/rag`；记录生成目录内的构建、vet 和测试结果。仓库根目录另外执行全量单测。
- [x] 7.2 写带 `integration` 标签的验收：专用 pgvector 测试实例中每个实例用随机新库，执行应用的 `migrate up`；用本地 HTTP 替身在 Ollama 协议层返回确定向量和引用并计数。通过 CLI 导入一份中文手册，HTTP 检索命中原文并且未调用生成接口；HTTP 问答引用正确段落。重复导入不重复，改端口后仅返回新值；模拟更新中途失败旧版仍可查。无关问题的测试向量确保阈值下无命中，断言不产生生成请求。所有服务 URL、配置、日志路径和数据库均隔离，不影响用户已有数据。
- [x] 7.3 写单独 `ragmodel` 标签的冒烟用例，连接使用者显式配置的本地 Ollama 和专用 pgvector 实例；模型已经拉取才运行。真实手册包含独特事实，例如默认端口 19081 → 29082；答案需包含当前事实且引用原文，不要求措辞逐字相同。测试无依据的确定性分支可用空库，另用有资料但不相关的问题观察真实阈值表现并记录，不把单个问题冒充质量基准。缺少环境、模型或扩展时说明未验证及原因；验收运行不可因用例 SKIP 而报通过。

## 不要做
不使用真实用户资料、不把资料送到外部模型、不静默下载大模型。不把 `go test -tags e2e` 的构建成功当成真实问答成功。不要为了让模型冒烟通过而写死端口或完整答案。

## 怎么算做完
前两条 `verify` 不要求运行 DB/Ollama（依赖未缓存时 Go 可能需要下载）。第三条有真实 pgvector 和可计数替身，第四条有真实 pgvector 和真实 Ollama；需能在 `-v` 输出中分别看到目标用例实际 PASS，记录使用的模型标识、向量维数和阈值。任一缺失明确标为未验证。

## 执行结果
- `TestE2E/rag` 实际生成独立项目，新增并注册 `order_item`，两次 build、vet、test 均通过。
- 随机 PostgreSQL 17 数据库上执行真实迁移和 pgvector 检索。使用可计数模型替身验证纯检索、无命中不生成、重复导入和更新失败保留旧数据；并发替换与事务回滚测试通过。
- 在生成出的独立 Go module 运行 `go test -race -tags 'integration ragmodel' -count=1 ./...` 通过。本机 Ollama 0.40.21，`bge-m3`（1024 维）和 `qwen3-coder:30b`，top-k=4、阈值=0.55。中文手册端口从 19081 更新到 29082 后，答案及引用均随之更新；无关问题返回无依据，无引用。此用例是冒烟验证，不代表一般问答质量。
- 未下载或验证示例中的另一生成模型 `qwen2.5:3b`；可选 Compose Ollama 容器仅校验配置。本次使用的临时数据库容器已关闭。
