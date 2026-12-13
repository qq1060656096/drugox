// Package pgstore 用 PostgreSQL 事务替换来源全文，并以 pgvector 余弦距离精确检索。
package pgstore

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/biz"
)

// Store 复用应用管理的数据库连接池，不取得其所有权。
type Store struct{ db *sql.DB }

var _ biz.Store = (*Store)(nil)

// New 创建项目本地的 pgvector 存储。
func New(db *sql.DB) *Store { return &Store{db} }

// vectorValue 编码成 pgvector 接受的文本，作为绑定参数而不是拼入 SQL。
func vectorValue(v []float32) (string, error) {
	if err := biz.CheckVector(v); err != nil {
		return "", err
	}
	b := make([]byte, 0, len(v)*8)
	b = append(b, '[')
	for i, x := range v {
		if i > 0 {
			b = append(b, ',')
		}
		b = strconv.AppendFloat(b, float64(x), 'g', -1, 32)
	}
	b = append(b, ']')
	return string(b), nil
}

// Replace 在数据库内串行化同一来源的替换；不同来源互不加锁。
func (s *Store) Replace(ctx context.Context, source, space string, chunks []biz.Embedded) error {
	if len(chunks) == 0 {
		return errors.New("rag: refusing empty replacement")
	}
	// 在加锁前准备参数；用同序的列数组一次写入整份文档，不逐片往返数据库。
	titles := make([]string, len(chunks))
	paragraphs := make([]int, len(chunks))
	offsets := make([]int, len(chunks))
	texts := make([]string, len(chunks))
	vectors := make([]string, len(chunks))
	for i, c := range chunks {
		v, err := vectorValue(c.Vector)
		if err != nil {
			return err
		}
		titles[i], paragraphs[i], offsets[i], texts[i], vectors[i] = c.Title, c.Paragraph, c.Offset, c.Text, v
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// 提交后回滚会返回 sql.ErrTxDone；其他情况下保留导致回滚的原始错误。
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `INSERT INTO rag_documents(source) VALUES ($1) ON CONFLICT DO NOTHING`, source); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `SELECT source FROM rag_documents WHERE source=$1 FOR UPDATE`, source); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM rag_chunks WHERE source=$1`, source); err != nil {
		return err
	}
	const insert = `INSERT INTO rag_chunks (source, ordinal, space, title, paragraph, char_offset, body, embedding)
SELECT $1, n, $2, title, paragraph, char_offset, body, v::vector
FROM unnest($3::text[], $4::integer[], $5::integer[], $6::text[], $7::text[])
     WITH ORDINALITY AS input(title, paragraph, char_offset, body, v, n)`
	if _, err := tx.ExecContext(ctx, insert, source, space, titles, paragraphs, offsets, texts, vectors); err != nil {
		return err
	}
	return tx.Commit()
}

// Search 过滤向量空间和最小相似度，再按距离、来源和序号确定性排序。
func (s *Store) Search(ctx context.Context, space string, v []float32, k int, minScore float64) ([]biz.Hit, error) {
	value, err := vectorValue(v)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT source, title, paragraph, char_offset, body, 1 - (embedding <=> $1::vector) AS score
FROM rag_chunks
WHERE space = $2 AND 1 - (embedding <=> $1::vector) >= $3
ORDER BY score DESC, source, ordinal LIMIT $4`, value, space, minScore, k)
	if err != nil {
		return nil, err
	}
	// 遍历结束时由 rows.Err 报告错误；提前返回时仍需释放连接。
	defer func() { _ = rows.Close() }()
	hits := []biz.Hit{}
	for rows.Next() {
		var h biz.Hit
		if err := rows.Scan(&h.Source, &h.Title, &h.Paragraph, &h.Offset, &h.Text, &h.Score); err != nil {
			return nil, err
		}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}
