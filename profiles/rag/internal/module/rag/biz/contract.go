// Package biz 定义 RAG 的数据和接口，不依赖数据库或推理服务。
package biz

import (
	"context"
	"errors"
	"math"
)

// Dimensions 是迁移中 vector 列的维数。嵌入模型还必须一致，仅维数相同不能混用。
const Dimensions = 1024

// Chunk 保存能在原文中定位的证据。Paragraph 从 1 开始，Offset 是该段内从 0 开始的字符偏移。
type Chunk struct {
	Source    string `json:"source"`
	Title     string `json:"title"`
	Paragraph int    `json:"paragraph"`
	Offset    int    `json:"offset"`
	Text      string `json:"text"`
}

// Embedded 是准备写入存储的片段和对应的向量。
type Embedded struct {
	Chunk
	Vector []float32
}

// Hit 是检索结果，分数为余弦相似度，越高越相关。
type Hit struct {
	Chunk
	Score float64 `json:"score"`
}

// Embedder 对一批文本返回等长、同序的向量。
type Embedder interface {
	Embed(context.Context, []string) ([][]float32, error)
}

// Store 按稳定来源键原子替换全部片段；Search 只返回同一模型空间内达到阈值的前 k 项。
type Store interface {
	Replace(ctx context.Context, source, space string, chunks []Embedded) error
	Search(ctx context.Context, space string, vector []float32, k int, minScore float64) ([]Hit, error)
}

// Draft 是生成器的答复；引用编号从 1 开始，对应本次命中的位置，不是模型自报的出处。
type Draft struct {
	Grounded   bool
	Answer     string
	References []int
}

// Generator 只根据给出的命中答复，证据不足时返回无依据状态。
type Generator interface {
	Generate(context.Context, string, []Hit) (Draft, error)
}

// CheckVector 拒绝不适合 pgvector 余弦距离的维数、零向量及非有限值。
func CheckVector(v []float32) error {
	if len(v) != Dimensions {
		return errors.New("rag: unexpected embedding dimension")
	}
	nonzero := false
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return errors.New("rag: non-finite embedding")
		}
		nonzero = nonzero || x != 0
	}
	if !nonzero {
		return errors.New("rag: zero embedding")
	}
	return nil
}
