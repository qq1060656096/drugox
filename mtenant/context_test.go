package mtenant

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestID(t *testing.T) {
	tests := []struct {
		name    string
		ctx     context.Context
		wantID  string
		wantErr error
	}{
		{name: "nil ctx", ctx: nil, wantErr: ErrNotFound},
		{name: "no id", ctx: context.Background(), wantErr: ErrNotFound},
		{name: "empty id", ctx: WithID(context.Background(), ""), wantErr: ErrNotFound},
		{name: "invalid id", ctx: WithID(context.Background(), "a b"), wantErr: ErrInvalidID},
		{name: "with id", ctx: WithID(context.Background(), "acme"), wantID: "acme"},
		{name: "inner id overrides outer", ctx: WithID(WithID(context.Background(), "acme"), "globex"), wantID: "globex"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, err := ID(tt.ctx)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Empty(t, id)
				assert.PanicsWithError(t, err.Error(), func() { MustID(tt.ctx) })
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantID, id)
			assert.Equal(t, tt.wantID, MustID(tt.ctx))
		})
	}
}

func TestIDInt64(t *testing.T) {
	tests := []struct {
		id      string // 空表示 ctx 里没有租户
		want    int64
		wantErr error
	}{
		{id: "1", want: 1},
		{id: "1024", want: 1024},
		{id: "9223372036854775807", want: 9223372036854775807},
		{id: "", wantErr: ErrNotFound},
		{id: "0", wantErr: ErrInvalidID},
		{id: "007", wantErr: ErrInvalidID},
		{id: "9223372036854775808", wantErr: ErrInvalidID},
		{id: "+5", wantErr: ErrInvalidID},
		{id: "-5", wantErr: ErrInvalidID},
		{id: "1e3", wantErr: ErrInvalidID},
		{id: "acme", wantErr: ErrInvalidID},
		{id: "1 2", wantErr: ErrInvalidID},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			ctx := context.Background()
			if tt.id != "" {
				ctx = WithID(ctx, tt.id)
			}
			n, err := IDInt64(ctx)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Zero(t, n)
				assert.PanicsWithError(t, err.Error(), func() { MustIDInt64(ctx) })
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, n)
			assert.Equal(t, tt.want, MustIDInt64(ctx))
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
		{id: "1024", want: true},
		{id: "acme.com", want: true},
		{id: "ops@acme.com", want: true},
		{id: "a+b", want: true},
		{id: strings.Repeat("a", 64), want: true},
		{id: "", want: false},
		{id: strings.Repeat("a", 65), want: false},
		{id: ".", want: false},
		{id: "..", want: false},
		{id: "-acme", want: false},
		{id: "_acme", want: false},
		{id: "@acme", want: false},
		{id: "ac me", want: false},
		{id: "acme/1", want: false},
		{id: "acme:1", want: false},
		{id: "acme#1", want: false},
		{id: "acme!", want: false},
		{id: "租户", want: false},
		{id: "acme\n", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			assert.Equal(t, tt.want, ValidID(tt.id))
		})
	}
}
