package mdb

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"
)

func TestWithLogger(t *testing.T) {
	first := slog.New(slog.DiscardHandler)
	last := slog.New(slog.DiscardHandler)
	assert.Same(t, slog.Default(), newOptions().log)
	assert.Same(t, last, newOptions(WithLogger(first), WithLogger(last)).log)
	assert.Same(t, slog.Default(), newOptions(WithLogger(first), WithLogger(nil)).log)
}

func TestWithGormConfig(t *testing.T) {
	var calls []int
	opts := newOptions(
		WithGormConfig(func(*gorm.Config) { calls = append(calls, 1) }),
		WithGormConfig(nil),
		WithGormConfig(func(*gorm.Config) { calls = append(calls, 2) }),
	)
	assert.Empty(t, calls, "callbacks must wait until a pool is opened")
	assert.Len(t, opts.hooks, 2)
	cfg := &gorm.Config{}
	for _, fn := range opts.hooks {
		fn(cfg)
	}
	assert.Equal(t, []int{1, 2}, calls)
}
