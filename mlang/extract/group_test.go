package extract

import (
	"go/token"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// at 返回 ID 为 id、出现在 files（斜杠分隔）里的消息。
func at(id string, files ...string) Message {
	m := text(id)
	for _, f := range files {
		m.Positions = append(m.Positions, token.Position{Filename: filepath.FromSlash(f), Line: 1})
	}
	return m
}

func TestGroupByDir(t *testing.T) {
	absUser, err := filepath.Abs("internal/module/user/user.go")
	require.NoError(t, err)

	tests := []struct {
		name       string
		msgs       []Message
		moduleRoot string // 为空时用 internal/module
		want       map[string][]Message
	}{
		{
			name: "module",
			msgs: []Message{at("A", "internal/module/article/handler.go")},
			want: map[string][]Message{"article": {at("A", "internal/module/article/handler.go")}},
		},
		{
			name: "nested directory in module",
			msgs: []Message{at("A", "internal/module/article/sub/x.go")},
			want: map[string][]Message{"article": {at("A", "internal/module/article/sub/x.go")}},
		},
		{
			name: "project level",
			msgs: []Message{at("A", "cmd/app/main.go")},
			want: map[string][]Message{"": {at("A", "cmd/app/main.go")}},
		},
		{
			name: "directly under module root",
			msgs: []Message{at("A", "internal/module/doc.go")},
			want: map[string][]Message{"": {at("A", "internal/module/doc.go")}},
		},
		{
			name: "sibling directory with same prefix",
			msgs: []Message{at("A", "internal/modules/x/x.go")},
			want: map[string][]Message{"": {at("A", "internal/modules/x/x.go")}},
		},
		{
			name: "positions split across groups",
			msgs: []Message{at("Save",
				"internal/module/article/a.go",
				"cmd/app/main.go",
				"internal/module/user/u.go",
				"internal/module/article/b.go",
			)},
			want: map[string][]Message{
				"article": {at("Save", "internal/module/article/a.go", "internal/module/article/b.go")},
				"user":    {at("Save", "internal/module/user/u.go")},
				"":        {at("Save", "cmd/app/main.go")},
			},
		},
		{
			name: "order kept",
			msgs: []Message{at("A", "internal/module/article/a.go"), at("B", "internal/module/article/b.go")},
			want: map[string][]Message{"article": {
				at("A", "internal/module/article/a.go"),
				at("B", "internal/module/article/b.go"),
			}},
		},
		{
			name: "absolute file path",
			msgs: []Message{{ID: "A", Other: "A", Positions: []token.Position{{Filename: absUser, Line: 1}}}},
			want: map[string][]Message{"user": {{ID: "A", Other: "A", Positions: []token.Position{{Filename: absUser, Line: 1}}}}},
		},
		{
			name:       "unclean module root",
			msgs:       []Message{at("A", "internal/module/article/handler.go")},
			moduleRoot: "./internal/module/",
			want:       map[string][]Message{"article": {at("A", "internal/module/article/handler.go")}},
		},
		{
			name: "no positions",
			msgs: []Message{text("A")},
			want: map[string][]Message{"": {text("A")}},
		},
		{
			name: "no messages",
			want: map[string][]Message{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := tt.moduleRoot
			if root == "" {
				root = "internal/module"
			}
			assert.Equal(t, tt.want, GroupByDir(tt.msgs, root))
		})
	}
}
