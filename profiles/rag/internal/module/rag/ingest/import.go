// Package ingest 校验、切分并同步导入一份文档。模型调用全部成功后才进入存储事务。
package ingest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/biz"
)

const (
	maxBytes   = 1 << 20
	maxChunks  = 512
	chunkRunes = 800
	batchSize  = 16
)

// Import 把 UTF-8 的 .md 或 .txt 正文按来源完整替换，成功时返回写入片段数。
func Import(ctx context.Context, store biz.Store, model biz.Embedder, space, source, ext string, r io.Reader) (int, error) {
	source = strings.TrimSpace(source)
	if source == "" || utf8.RuneCountInString(source) > 200 || !utf8.ValidString(source) || strings.ContainsRune(source, 0) {
		return 0, errors.New("rag: invalid source key")
	}
	ext = strings.ToLower(ext)
	if ext != ".md" && ext != ".txt" {
		return 0, errors.New("rag: expected a .md or .txt file")
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return 0, err
	}
	if len(data) > maxBytes || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return 0, errors.New("rag: expected UTF-8 text of at most 1 MiB without NUL bytes")
	}
	chunks, err := split(source, ext == ".md", string(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	if err != nil {
		return 0, err
	}
	for start := 0; start < len(chunks); start += batchSize {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		batch := chunks[start:min(start+batchSize, len(chunks))]
		texts := make([]string, len(batch))
		for i, c := range batch {
			texts[i] = c.Text
			if c.Title != "" {
				texts[i] = c.Title + "\n" + c.Text
			}
		}
		vectors, err := model.Embed(ctx, texts)
		if err != nil {
			return 0, err
		}
		if len(vectors) != len(batch) {
			return 0, errors.New("rag: embedding count mismatch")
		}
		for i, v := range vectors {
			if err := biz.CheckVector(v); err != nil {
				return 0, err
			}
			batch[i].Vector = v
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := store.Replace(ctx, source, space, chunks); err != nil {
		return 0, err
	}
	return len(chunks), nil
}

// split 用空行或 Markdown 标题分段，超长段按字符分片，不拆 UTF-8 字节。
func split(source string, markdown bool, text string) ([]biz.Embedded, error) {
	var chunks []biz.Embedded
	var lines []string
	var title string
	paragraph := 0
	flush := func() error {
		if len(lines) == 0 {
			return nil
		}
		paragraph++
		body := []rune(strings.Join(lines, "\n"))
		lines = nil
		for offset := 0; offset < len(body); offset += chunkRunes {
			if len(chunks) >= maxChunks {
				return errors.New("rag: too many chunks")
			}
			chunks = append(chunks, biz.Embedded{Chunk: biz.Chunk{Source: source, Title: title, Paragraph: paragraph, Offset: offset, Text: string(body[offset:min(offset+chunkRunes, len(body))])}})
		}
		return nil
	}
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		rest := strings.TrimLeft(trimmed, "#")
		hashes := len(trimmed) - len(rest)
		heading := markdown && hashes >= 1 && hashes <= 6 && strings.HasPrefix(rest, " ")
		if trimmed == "" || heading {
			if err := flush(); err != nil {
				return nil, err
			}
			if heading {
				title = strings.TrimSpace(rest)
				if utf8.RuneCountInString(title) > 200 {
					return nil, errors.New("rag: heading exceeds 200 characters")
				}
			}
			continue
		}
		lines = append(lines, line)
	}
	if err := flush(); err != nil {
		return nil, err
	}
	if len(chunks) == 0 {
		return nil, errors.New("rag: empty document")
	}
	return chunks, nil
}
