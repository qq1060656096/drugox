// Package query 检索与问题相关的证据，并校验回答中的引用。
package query

import (
	"context"
	"errors"
	"math"
	"strings"

	"github.com/qq1060656096/drugox/mvalid"
	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/biz"
)

// Input 是检索和问答共用的输入。
type Input struct {
	Question string `json:"question" validate:"required,max=1024"`
}

// Answer 仅返回从本次命中解析出的出处，不采用模型给出的文件名或原文。
type Answer struct {
	Grounded  bool      `json:"grounded"`
	Answer    string    `json:"answer"`
	Citations []biz.Hit `json:"citations"`
}

// Service 共用检索逻辑；命中为空时不调用生成器。
type Service struct {
	store     biz.Store
	model     biz.Embedder
	generator biz.Generator
	space     string
	k         int
	minScore  float64
}

// New 校验检索边界，k 限制送给生成模型的最大证据数。
func New(store biz.Store, model biz.Embedder, gen biz.Generator, space string, k int, minScore float64) (*Service, error) {
	if k < 1 || k > 8 || math.IsNaN(minScore) || minScore < -1 || minScore > 1 || strings.TrimSpace(space) == "" {
		return nil, errors.New("rag: invalid retrieval configuration")
	}
	return &Service{store, model, gen, space, k, minScore}, nil
}

// Search 只调用嵌入模型和存储，不调用生成模型。
func (s *Service) Search(ctx context.Context, in Input) ([]biz.Hit, error) {
	in.Question = strings.TrimSpace(in.Question)
	if err := mvalid.Validate(ctx, in); err != nil {
		return nil, err
	}
	v, err := s.model.Embed(ctx, []string{in.Question})
	if err != nil {
		return nil, err
	}
	if len(v) != 1 {
		return nil, errors.New("rag: expected one query vector")
	}
	if err := biz.CheckVector(v[0]); err != nil {
		return nil, err
	}
	return s.store.Search(ctx, s.space, v[0], s.k, s.minScore)
}

// Ask 把从 1 开始的引用编号映射回本次原文，并拒绝没有有效引用的肯定回答。
func (s *Service) Ask(ctx context.Context, in Input) (Answer, error) {
	hits, err := s.Search(ctx, in)
	if err != nil {
		return Answer{}, err
	}
	out := Answer{Citations: []biz.Hit{}}
	if len(hits) == 0 {
		return out, nil
	}
	draft, err := s.generator.Generate(ctx, strings.TrimSpace(in.Question), hits)
	if err != nil {
		return Answer{}, err
	}
	if !draft.Grounded {
		if len(draft.References) != 0 {
			return Answer{}, errors.New("rag: unexpected citations for unsupported answer")
		}
		return out, nil
	}
	if strings.TrimSpace(draft.Answer) == "" || len(draft.References) == 0 {
		return Answer{}, errors.New("rag: missing answer or citations")
	}
	seen := make(map[int]bool)
	for _, n := range draft.References {
		if n < 1 || n > len(hits) {
			return Answer{}, errors.New("rag: invalid citation number")
		}
		if !seen[n] {
			seen[n] = true
			out.Citations = append(out.Citations, hits[n-1])
		}
	}
	out.Grounded = true
	out.Answer = strings.TrimSpace(draft.Answer)
	return out, nil
}
