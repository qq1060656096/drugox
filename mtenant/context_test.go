package mtenant

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIDFromContext(t *testing.T) {
	tests := []struct {
		name   string
		ctx    context.Context
		wantID string
		wantOK bool
	}{
		{name: "nil ctx", ctx: nil},
		{name: "no id", ctx: context.Background()},
		{name: "empty id", ctx: WithID(context.Background(), "")},
		{name: "with id", ctx: WithID(context.Background(), "acme"), wantID: "acme", wantOK: true},
		{
			name:   "inner id overrides outer",
			ctx:    WithID(WithID(context.Background(), "acme"), "globex"),
			wantID: "globex",
			wantOK: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, ok := IDFromContext(tt.ctx)
			assert.Equal(t, tt.wantID, id)
			assert.Equal(t, tt.wantOK, ok)
		})
	}
}

func TestValidID(t *testing.T) {
	tests := []struct {
		id   string
		want bool
	}{
		{id: "acme", want: true},
		{id: "ACME_01-x", want: true},
		{id: "a", want: true},
		{id: strings.Repeat("a", 64), want: true},
		{id: "", want: false},
		{id: strings.Repeat("a", 65), want: false},
		{id: "acme.com", want: false},
		{id: "ac me", want: false},
		{id: "acme/1", want: false},
		{id: "租户", want: false},
		{id: "acme\n", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			assert.Equal(t, tt.want, ValidID(tt.id))
		})
	}
}
