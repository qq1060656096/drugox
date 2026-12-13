---
id: ch04
title: 用 pgvector 实现原子替换和检索
part: 2
depends_on: [ch01]
status: completed
touches:
  - profiles/rag/migrations/**
  - profiles/rag/internal/module/rag/data/pgstore/**
verify:
  - go test -count=1 ./profiles/rag/migrations ./profiles/rag/internal/module/rag/data/pgstore
  - 'test -n "$DRUGOX_TEST_POSTGRES_DSN" && go test -v -tags integration -count=1 ./profiles/rag/internal/module/rag/data/pgstore'
---

## 目标
同一来源每次只存在一个完整版本；真实 pgvector 检索按余弦相关性排序，未达阈值或空间不匹配的向量不能成为证据。

## 背景
使用 `profiles/rag/internal/module/rag/biz` 的存储契约，复用 `mdb/postgres`、`mmigrate` 和已有 GORM/pgx 依赖。参照 `profiles/standard/migrations/embed.go`、`embed_test.go` 与 `mmigrate/README.md`。本章不用等导入、问答或模型适配器。

## 步骤
- [x] 4.1 在 `migrations/default/` 加从 `000001` 开始的 PostgreSQL 专属迁移，名字按 `<序号>_<UTC日期>_<说明>.rag.postgres.sql`。启用 `vector` 扩展，建来源（稳定键唯一）和片段（来源、序号唯一，含标题、位置、原文、模型空间及定维向量），索引满足查找来源的需要。用 `migrations.FS` 嵌入，不用 AutoMigrate。首版精确检索，不要求 ANN 索引。
- [x] 4.2 SQL 参数绑定来源、向量、空间、阈值和 k；禁止把用户输入拼到 SQL。事务内先建立/锁定来源行，再删旧片段、批量插入新片段，最后提交；同一来源并发导入结果必须是某一份完整文档。Search 一条语句完成空间过滤、阈值过滤和 top-k：相似度 `1 - (a <=> b)`，距离升序、相同距离用稳定来源和片段序号打破平局。拒绝非有限值、零向量和错误维度。
- [x] 4.3 使用启用 pgvector、允许创建临时测试数据库的专用 PostgreSQL 服务；用随机库名创建测试库，执行真实迁移，两次执行无副作用，结束仅删除该库。用固定非零向量验证距离方向、边界、top-k 和空数组；验证重复导入、更换模型空间、同来源并发写及事务中途插入失败保留旧片段，另一来源不受影响。

## 不要做
不连接共享业务库、不复用开发表清库、不宣称普通 PostgreSQL 镜像自带 pgvector。不要在持有事务时等模型；行锁与事务只服务写入。

## 怎么算做完
第一条命令不需要数据库。第二条需要专用 DSN 和支持本章迁移的 pgvector 实例，必须看到实际集成用例 PASS 而非 SKIP；未提供环境时记录未验证。不得把 Go 测试无用例或被跳过当成成功。

## 执行结果
在 PostgreSQL 17 + pgvector 的随机测试库验证了余弦排序、跨空间隔离、同来源并发替换和写入失败回滚；最终存储使用一次参数化批量 INSERT。
