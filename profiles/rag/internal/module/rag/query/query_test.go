package query

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/biz"
	"github.com/stretchr/testify/require"
)

type fake struct {
	biz.Store
	hits                         []biz.Hit
	draft                        biz.Draft
	embeds, searches, chats      int
	embedErr, searchErr, chatErr error
}

func (f *fake) Embed(_ context.Context, _ []string) ([][]float32, error) {
	f.embeds++
	v := make([]float32, biz.Dimensions)
	v[0] = 1
	return [][]float32{v}, f.embedErr
}
func (f *fake) Search(_ context.Context, _ string, _ []float32, _ int, _ float64) ([]biz.Hit, error) {
	f.searches++
	return f.hits, f.searchErr
}
func (f *fake) Generate(_ context.Context, _ string, _ []biz.Hit) (biz.Draft, error) {
	f.chats++
	return f.draft, f.chatErr
}

// TestAsk 区分无依据、依赖故障和无效引用。
func TestAsk(t *testing.T) {
	failure := errors.New("unavailable")
	hit := biz.Hit{Chunk: biz.Chunk{Source: "manual", Text: "42"}}
	for _, tc := range []struct {
		name                string
		deps                fake
		question            string
		fail, grounded      bool
		embed, search, chat int
	}{
		{"invalid question", fake{}, "  ", true, false, 0, 0, 0},
		{"embedding failure", fake{embedErr: failure}, "port?", true, false, 1, 0, 0},
		{"storage failure", fake{searchErr: failure}, "port?", true, false, 1, 1, 0},
		{"no evidence", fake{}, "port?", false, false, 1, 1, 0},
		{"model abstains", fake{hits: []biz.Hit{hit}}, "port?", false, false, 1, 1, 1},
		{"generator failure", fake{hits: []biz.Hit{hit}, chatErr: failure}, "port?", true, false, 1, 1, 1},
		{"invalid reference", fake{hits: []biz.Hit{hit}, draft: biz.Draft{Grounded: true, Answer: "42", References: []int{2}}}, "port?", true, false, 1, 1, 1},
		{"missing references", fake{hits: []biz.Hit{hit}, draft: biz.Draft{Grounded: true, Answer: "42"}}, "port?", true, false, 1, 1, 1},
		{"valid references", fake{hits: []biz.Hit{hit}, draft: biz.Draft{Grounded: true, Answer: "42", References: []int{1, 1}}}, "端口？", false, true, 1, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &tc.deps
			s, err := New(f, f, f, "bge:1024", 2, .5)
			require.NoError(t, err)
			a, err := s.Ask(t.Context(), Input{tc.question})
			if tc.fail {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.grounded, a.Grounded)
				if a.Grounded {
					require.Equal(t, []biz.Hit{hit}, a.Citations)
				} else {
					require.Equal(t, []biz.Hit{}, a.Citations)
				}
			}
			require.Equal(t, []int{tc.embed, tc.search, tc.chat}, []int{f.embeds, f.searches, f.chats})
		})
	}
}

// TestConfiguration 验证检索参数边界。
func TestConfiguration(t *testing.T) {
	for _, tc := range []struct {
		k     int
		score float64
	}{{0, .5}, {9, .5}, {1, 1.1}, {1, -1.1}, {1, math.NaN()}} {
		_, err := New(nil, nil, nil, "bge", tc.k, tc.score)
		require.Error(t, err)
	}
}
