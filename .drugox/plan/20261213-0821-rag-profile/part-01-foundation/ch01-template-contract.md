---
id: ch01
title: 建立可生成的模板与模块接口
part: 1
depends_on: []
status: completed
touches:
  - profiles/rag/profile.yaml
  - profiles/rag/go.mod.tmpl
  - profiles/rag/.air.toml
  - profiles/rag/.dockerignore
  - profiles/rag/.gitignore
  - profiles/rag/.env.example
  - profiles/rag/CLAUDE.md
  - profiles/rag/Dockerfile
  - profiles/rag/Makefile
  - profiles/rag/config/config.yaml
  - profiles/rag/cmd/app/main.go
  - profiles/rag/internal/module/hello/**
  - profiles/rag/internal/module/rag/biz/contract*.go
  - profiles/profiles_test.go
verify:
  - go test -count=1 ./profiles ./cmd/drugox/internal/cli ./profiles/rag/...
  - go run ./cmd/drugox new --help | grep -E '^[[:space:]]+rag[[:space:]]'
---

## 目标
创建可以由现有 CLI 发现、生成和编译的第六个模板；用明确的窄接口让下一篇的四项工作互不等待。

## 背景
`profiles/doc.go` 定义嵌入约定。公共文件以 `profiles/profiles.go` 的 `SharedFiles` 为准，逐字节从 `profiles/lite` 复制。`cmd/drugox/e2e_test.go` 会在生成项目中找到样板导入及 `hello.Module()`，再生成并注册另一模块；入口须保留这个约定。

## 步骤
- [x] 1.1 以 lite 为骨架，名为 `rag`，`module_template: internal/module/hello`。更新模板专属导入前缀及应用名，保留 `{{.Dir}}` 提示和 `go.mod.tmpl`；配置只放已注册的模块段。`go.mod` 不放模板内。
- [x] 1.2 在 RAG 模块的 `biz` 定义片段（稳定来源键、标题、从 1 开始的原文段落区间、原文）、带向量片段、带余弦分数的命中和有依据/无依据答复。约定 `Embedder.Embed(ctx,texts)` 保序一进一出；`Store.Replace(ctx,source,space,chunks)` 全有或全无；`Store.Search(ctx,space,vector,k,minScore)` 只返回合格命中；`Generator.Generate(ctx,question,hits)` 返回答复文本及所引用的命中编号。接口收 `context.Context`，明确接口形参、返回值及编号基数，写契约测试或示例。`space` 包含嵌入模型标识与维数，不同空间不可混查；首版固定一种受支持维数（建议 1024，以匹配本地多语言嵌入模型），错误维数一律拒绝。把限制集中在契约，后续章不得另定常量。
- [x] 1.3 在发现测试要求包含 `rag` 且样板是 `hello`；保证未传 `--profile` 的行为不变。确认共享文件和模板文本替换测试都通过。

## 不要做
不改 CLI 注册表、不改现有五种模板、不实现数据库或模型调用。不要提前向没有注册的 `rag` 模块写运行时配置。所有后续包都留在此 profile 内，可直接用 Go 标准库和仓库已有依赖。

## 怎么算做完
`verify` 第一项通过发现、公共文件、生成器和模板测试；第二项在真实命令帮助里查到 `rag`。下一篇只导入 `biz` 的契约即可实现，不需要修改本章文件。

## 执行结果
模板发现、共享文件与 CLI 生成测试通过。`rag` 是独立模板，`hello` 仍是 module new 样板。
