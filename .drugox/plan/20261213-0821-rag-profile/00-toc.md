# 0.3.x：本地 RAG 项目模板

**目标**：`drugox new --profile rag` 生成一个可运行的 Go 项目。向项目导入中文部署手册后，能单独查看检索命中的原文，也能得到带可定位出处的答案。修改手册并用同一来源重新导入，只能查到新版本；导入失败仍能查到旧版；库里没有依据时不请求生成模型。

**现状**：基线 `0.3.x` 建自 `origin/0.2.x` 的 `77cdfb1`。`profiles/embed.go`、`profiles/profiles.go` 自动发现含 `profile.yaml` 的模板，无须给 CLI 增加分支。`profiles/lite` 提供 `hello` 样板与公共文件；`profiles/standard/cmd/app/main.go` 示范注册模块和迁移；`mdb/postgres` 注册 PostgreSQL 驱动，`mmigrate` 支持 PostgreSQL 事务迁移。`profiles/profiles_test.go` 检查文件一致性，`cmd/drugox/internal/cli/new_test.go` 遍历模板验证生成，`cmd/drugox/e2e_test.go` 在实际生成项目里验证新增模块后仍可构建。现有用例不覆盖 RAG，也没有现成的向量检索或模型客户端。

**已确认的方向**：`rag` 是独立模板，`hello` 仍是生成新模块的样板。文本和向量存在 PostgreSQL + pgvector；嵌入与生成走本地 Ollama。首版只导入 UTF-8 Markdown/纯文本，不做文件上传、PDF/OCR、队列、多租户、Redis 或公共 `mrag` 包。单元测试不连外部服务、不拉模型。下面的入口和参数是本版拟采用的具体契约。

| 使用者动作 | 成功结果 | 失败或无命中 |
| --- | --- | --- |
| `app rag import --source deploy docs/deploy.md` | `deploy` 是稳定来源键，不依赖文件所在机器；原子替换全部片段 | 读文件、向量化或写库失败返回非零退出码；原内容仍可查 |
| `POST /rag/search`，JSON `{"question":"默认监听哪个端口？"}` | 按相似度返回最多 top-k 个带 `source`、标题、段落位置和原文的片段 | 没有达标的片段返回空数组；模型或数据库故障不是空结果 |
| `POST /rag/ask`，同一请求体 | 只使用命中片段生成答案，返回答案和经过校验的引用 | 无依据返回 `grounded:false`、空引用和本地化说明；无命中时生成调用数为零 |

**任务文件**：[模板与契约](part-01-foundation/ch01-template-contract.md) · [同步导入](part-02-pipeline/ch02-ingest.md) · [检索与问答](part-02-pipeline/ch03-retrieve-answer.md) · [pgvector 存储](part-02-pipeline/ch04-pgvector-store.md) · [Ollama 客户端](part-02-pipeline/ch05-ollama.md) · [装配与文档](part-03-delivery/ch06-wire-and-document.md) · [端到端验收](part-03-delivery/ch07-acceptance.md)

## 第1篇 模板与契约

### 第1章 建立可生成的模板与模块接口
- 1.1 建立模板骨架并保持 `hello` 独立
- 1.2 定义数据、接口及向量空间约束
- 1.3 锁定发现和配置边界

## 第2篇 实现入库与问答（第2至5章可并行，只依赖第1章）

### 第2章 切分文档并编排同步导入
- 2.1 读入并校验 Unicode 文档
- 2.2 保留标题与段落，生成有界片段
- 2.3 批量向量化并一次提交替换

### 第3章 检索片段并生成带出处的回答
- 3.1 校验问题，计算查询向量，返回命中
- 3.2 实现无依据分支与引用校验
- 3.3 用假依赖区分空结果和故障

### 第4章 用 pgvector 实现原子替换和检索
- 4.1 用项目迁移建立来源、片段和向量列
- 4.2 串行化同一来源的替换，按余弦相似度检索
- 4.3 在专用测试库验证排序、回滚与重复导入

### 第5章 接入 Ollama 的嵌入与生成接口
- 5.1 实现批量嵌入并验证模型输出
- 5.2 实现基于证据的生成和引用编号解析
- 5.3 用本地 HTTP 替身覆盖超时及错误响应

## 第3篇 发布模板与验证

### 第6章 装配应用、入口和本地开发环境
- 6.1 注册模块、迁移和配置，接入 CLI 与 HTTP
- 6.2 提供 Compose 和显式的模型准备步骤
- 6.3 同步中英文使用说明、模板导览和翻译

### 第7章 验收生成项目与真实检索（依赖第6章）
- 7.1 在生成项目里验证新模块与迁移
- 7.2 用真实 pgvector 与可计数的模型替身验证完整链路
- 7.3 用本地真实模型复查手册场景，分别记录结果

每篇按顺序执行；只有第2篇的四章可以独立开发。根目录 `go test ./...` 不能代替生成项目端到端测试或真实向量库测试。每章的文件边界、命令及外部服务前提见对应任务；执行进度记在章文件，不在目录里修改。
