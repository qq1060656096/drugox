package mlog

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWithAttrs(t *testing.T) {
	rid := slog.String("request_id", "r1")
	tid := slog.String("x-tenant-id", "t1")
	tid2 := slog.String("x-tenant-id", "t2")

	tests := []struct {
		name string
		ctx  func() context.Context
		want []slog.Attr
	}{
		{name: "nil ctx", ctx: func() context.Context { return nil }},
		{name: "no attrs", ctx: context.Background},
		{
			name: "empty call keeps ctx",
			ctx:  func() context.Context { return WithAttrs(context.Background()) },
		},
		{
			name: "single call",
			ctx:  func() context.Context { return WithAttrs(context.Background(), rid, tid) },
			want: []slog.Attr{rid, tid},
		},
		{
			name: "nested calls append",
			ctx: func() context.Context {
				return WithAttrs(WithAttrs(context.Background(), rid), tid)
			},
			want: []slog.Attr{rid, tid},
		},
		{
			name: "same key is not overwritten",
			ctx: func() context.Context {
				return WithAttrs(WithAttrs(context.Background(), tid), tid2)
			},
			want: []slog.Attr{tid, tid2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AttrsFromContext(tt.ctx())
			assert.Equal(t, len(tt.want), len(got))
			for i := range tt.want {
				assert.True(t, tt.want[i].Equal(got[i]), "attr %d: want %v, got %v", i, tt.want[i], got[i])
			}
		})
	}
}

func TestWithAttrsDoesNotAffectParent(t *testing.T) {
	parent := WithAttrs(context.Background(), slog.String("a", "1"))
	child1 := WithAttrs(parent, slog.String("b", "2"))
	child2 := WithAttrs(parent, slog.String("c", "3"))

	assert.Len(t, AttrsFromContext(parent), 1)
	assert.Equal(t, "b", AttrsFromContext(child1)[1].Key)
	assert.Equal(t, "c", AttrsFromContext(child2)[1].Key)

	// 修改返回的切片不影响 ctx 里保存的字段
	got := AttrsFromContext(parent)
	got[0] = slog.String("x", "y")
	assert.Equal(t, "a", AttrsFromContext(parent)[0].Key)
}

func TestContextAttrsInLogs(t *testing.T) {
	ctx := WithAttrs(context.Background(), slog.String("request_id", "r1"))
	ctx = WithAttrs(ctx, slog.String("x-tenant-id", "t1"))

	tests := []struct {
		name string
		log  func(l *Logger)
		want map[string]any
	}{
		{
			name: "root logger",
			log:  func(l *Logger) { l.Slog().InfoContext(ctx, "m", "k", "v") },
			want: map[string]any{"request_id": "r1", "x-tenant-id": "t1", "k": "v"},
		},
		{
			name: "channel",
			log:  func(l *Logger) { l.Channel("order").InfoContext(ctx, "m") },
			want: map[string]any{"channel": "order", "request_id": "r1", "x-tenant-id": "t1"},
		},
		{
			name: "with attrs",
			log:  func(l *Logger) { l.Channel("order").With("user", "u1").InfoContext(ctx, "m") },
			want: map[string]any{"channel": "order", "user": "u1", "request_id": "r1", "x-tenant-id": "t1"},
		},
		{
			name: "with group",
			log:  func(l *Logger) { l.Channel("order").WithGroup("g").InfoContext(ctx, "m", "k", "v") },
			want: map[string]any{
				"channel": "order",
				"g":       map[string]any{"k": "v", "request_id": "r1", "x-tenant-id": "t1"},
			},
		},
		{
			name: "without ctx",
			log:  func(l *Logger) { l.Channel("order").Info("m") },
			want: map[string]any{"channel": "order"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b := &memOutput{}, &memOutput{}
			l := newMemLogger(t, "", a, b)

			tt.log(l)

			for _, out := range []*memOutput{a, b} {
				recs := out.records(t)
				require.Len(t, recs, 1)
				got := recs[0]
				for _, k := range []string{"time", "level", "msg"} {
					delete(got, k)
				}
				assert.Equal(t, tt.want, got)
			}
		})
	}
}
