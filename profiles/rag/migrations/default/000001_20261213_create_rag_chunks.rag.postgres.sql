-- 来源行同时是并发替换的锁；向量维数与 biz.Dimensions 及默认嵌入模型一致。
CREATE EXTENSION IF NOT EXISTS vector;
CREATE TABLE rag_documents (
    source TEXT PRIMARY KEY
);
CREATE TABLE rag_chunks (
    source TEXT NOT NULL REFERENCES rag_documents(source) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL,
    space TEXT NOT NULL,
    title TEXT NOT NULL,
    paragraph INTEGER NOT NULL CHECK (paragraph > 0),
    char_offset INTEGER NOT NULL CHECK (char_offset >= 0),
    body TEXT NOT NULL,
    embedding vector(1024) NOT NULL,
    PRIMARY KEY (source, ordinal)
);

COMMENT ON COLUMN rag_documents.source IS '文档来源的唯一标识，重新导入同一来源时替换其全部片段';

COMMENT ON COLUMN rag_chunks.source IS '片段所属的文档来源标识';
COMMENT ON COLUMN rag_chunks.ordinal IS '片段在文档中的序号，从 1 开始';
COMMENT ON COLUMN rag_chunks.space IS '向量空间标识，由嵌入模型名和向量维数组成';
COMMENT ON COLUMN rag_chunks.title IS '片段所属的 Markdown 标题，无标题时为空字符串';
COMMENT ON COLUMN rag_chunks.paragraph IS '片段所在的段落编号，从 1 开始';
COMMENT ON COLUMN rag_chunks.char_offset IS '片段起点在段落内的字符偏移量，从 0 开始，按 Unicode 码点计数';
COMMENT ON COLUMN rag_chunks.body IS '片段正文，不含标题';
COMMENT ON COLUMN rag_chunks.embedding IS '用于相似度检索的 1024 维片段向量';
