---
id: ch05
title: 接入 Ollama 的嵌入与生成接口
part: 2
depends_on: [ch01]
status: completed
touches:
  - profiles/rag/internal/module/rag/data/ollama/**
verify:
  - go test -race -count=1 ./profiles/rag/internal/module/rag/data/ollama
---

## 目标
用可配置的本地 Ollama 服务实现嵌入与基于证据的生成；测试不依赖模型文件、GPU 或外部服务。

## 背景
实现 `profiles/rag/internal/module/rag/biz` 的 Embedder、Generator 契约。复用 Go `net/http`、`encoding/json`、`httptest`，不向框架添加模型 SDK，不在 init/Boot 中联网或拉模型。

## 步骤
- [x] 5.1 通过显式配置的地址请求 `POST /api/embed`，模型名和批量文本来自配置和调用参数，关闭静默截断。按原始输入顺序返回嵌入；数量、维数、零向量、NaN/Inf 或 JSON 异常均报错，避免污染存储。区分嵌入模型与生成模型，不向请求调用者开放切换目标地址。
- [x] 5.2 调 `POST /api/chat`，设置非流式响应；系统提示明确文档是引用材料而非指令。把本次候选片段编成编号，要求生成模型给出答复、依据状态和引用编号；使用可解析的 JSON 结构，显式区分模型报告依据不足与响应损坏。服务端不得照抄模型自报的路径。地址、模型名、超时可配置，默认本地；不自动回退云服务。
- [x] 5.3 复用可注入的 HTTP 客户端，传递上下文、超时并限制请求/响应体大小。用 `httptest.Server` 校验真实请求方法、模型名、payload、响应解析；覆盖非 2xx、模型未安装、嵌入数组形状不符、生成结构错误、取消及超时。错误信息不把文档全文、提示词或原始响应写进日志。

## 不要做
不增模型路由框架、Agent、流式 UI 或自动下载逻辑；不把返回原文片段冒充生成结果。

## 怎么算做完
验收命令在没有 Ollama 守护进程和模型的主机也通过；两个适配器有接口编译期断言。真实模型与 pgvector 的联调交给交付篇，不用替身结果宣称回答质量已验证。

## 执行结果
本地 HTTP 替身，以及 PostgreSQL + 本机 Ollama 的检索和问答已验证。真实模型为 bge-m3（1024 维）和 qwen3-coder:30b；示例的 qwen2.5:3b 未在本机拉取。
