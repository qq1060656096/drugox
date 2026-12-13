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
