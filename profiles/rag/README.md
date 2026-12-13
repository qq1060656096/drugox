# drugox-rag

简体中文 | [English](README.en.md)

把本地 Markdown 或纯文本文档变成可检索的知识库：Ollama 计算向量，PostgreSQL + pgvector 存储原文和向量；问答只使用命中片段，返回可核对的出处。应用不需要 Redis、消息队列或云端密钥。

## 从零运行

如果还没有生成项目，用 Go 1.27 或更高版本安装脚手架，确保 Go 的二进制安装目录在 `PATH` 中，然后生成 `mykb/`：

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
drugox new mykb --profile rag --mod-path example.com/mykb
cd mykb
```

需要 Go 1.27、Docker Compose 和本地 Ollama。下面的应用命令在**生成项目根目录**执行。应用运行在宿主机，Compose 的 PostgreSQL 只监听 `127.0.0.1:15432`；示例密码仅供本机开发。

```bash
cp .env.example .env
make up
make migrate
```

启动本机 Ollama（默认 `127.0.0.1:11434`），显式准备两个模型。下载需要网络和数 GB 磁盘；推理使用本机内存，显存不足时会较慢。应用、迁移和单测都不自动下载模型。

```bash
ollama pull bge-m3
ollama pull qwen2.5:3b
```

没有本机服务时，可改用 Compose 中的 Ollama；不要同时启动两份占用 11434 的服务：

```bash
docker compose --profile models up -d ollama
docker compose exec ollama ollama pull bge-m3
docker compose exec ollama ollama pull qwen2.5:3b
```

## 导入、检索、问答

```bash
printf '# 部署手册\n\n服务的默认监听端口是 19081。\n' > deploy.md
go run ./cmd/app rag import --source deploy deploy.md
go run ./cmd/app serve
```

从另一个终端查询。`search` 不调用生成模型，适合先核对检索质量：

```bash
curl -sS -H 'Content-Type: application/json' -d '{"question":"部署手册中服务的默认监听端口是多少？"}' http://127.0.0.1:8080/rag/search
curl -sS -H 'Content-Type: application/json' -d '{"question":"部署手册中服务的默认监听端口是多少？"}' http://127.0.0.1:8080/rag/ask
```

`search` 的 `hits` 按余弦相似度降序排列，包含 `source`、`title`、`paragraph`（从 1 开始的正文段号）、`offset`（段内从 0 开始的字符偏移）、`text` 和 `score`。`ask` 返回 `grounded`、`answer`、`citations`。引用由服务从本次命中解析，不接受模型自报的文件名。如果没有片段达到阈值，`search` 返回 `{"hits":[]}`，`ask` 不调用生成模型，返回 `{"grounded":false,"answer":"未找到依据","citations":[]}`。模型或数据库故障返回错误，不会伪装成无命中。非空命中也不保证回答正确，引用是复核依据。

用同一 `--source` 再导入会完整替换该来源；任一批向量化或写库失败，旧版本保留。不同来源独立。将 `deploy.md` 的端口改为 `29082` 后重新执行导入命令，再检索应只看到新端口。只支持 UTF-8 `.md`/`.txt`，每份不超过 1 MiB、512 个片段；按空行和 Markdown ATX 标题分段，长段每 800 个字符切分。HTTP 不接受文件路径。

## 配置与测试

- `.env` 控制 `OLLAMA_URL`、`RAG_EMBED_MODEL`、`RAG_CHAT_MODEL`、`DB_DEFAULT_DSN`、`HTTP_ADDR`。默认地址是从宿主机访问；若自行将应用容器化，改用容器网络地址（Compose 服务分别为 `postgres:5432`、`ollama:11434`），并配置容器内监听地址。使用远程 Ollama 时问题和证据将发往该服务。示例没有鉴权，不要直接对公网开放。
- 向量列固定为 1024 维，默认 `bge-m3`。不同嵌入模型的向量不混查；换模型或覆盖同名模型后须按来源重新导入。换维数还需新迁移和修改 `biz.Dimensions`。换问答模型不用重新导入。
- `config/config.yaml`：`rag.top_k` 默认 4（1–8），`rag.min_score` 默认 0.55（余弦相似度，不是概率）。用自己的相关/无关问题校准；提高阈值会减少命中。
- `make test`：无需数据库或模型；`make test-integration`：真实临时 PostgreSQL 数据库 + 本地 HTTP 模型替身，需要测试库账号有建库权限；真实问答冒烟见下。`make down` 停止 Compose 服务并保留卷；停止宿主机应用按 Ctrl-C。

```bash
DRUGOX_TEST_POSTGRES_DSN='postgres://rag:rag_dev@127.0.0.1:15432/postgres?sslmode=disable' DRUGOX_TEST_OLLAMA_URL=http://127.0.0.1:11434 go test -tags ragmodel -run TestLocalModel -v -count=1 ./cmd/app
```

业务模块在 `internal/module/rag`；`drugox module new` 仍复制 `hello`，不会复制知识库或建表迁移。开发约定见 [AGENTS.md](AGENTS.md)。
