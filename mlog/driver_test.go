package mlog

import (
	"io"
	"log/slog"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRegisterPanics(t *testing.T) {
	f := func(OutputConfig, *slog.HandlerOptions) (slog.Handler, io.Closer, error) {
		return slog.DiscardHandler, nil, nil
	}
	tests := []struct {
		name    string
		driver  string
		factory Factory
		wantMsg string
	}{
		{name: "nil factory", driver: "nil-factory", factory: nil, wantMsg: "mlog: Register factory is nil"},
		{name: "duplicate builtin", driver: "console", factory: f, wantMsg: "mlog: Register called twice for driver console"},
		{name: "duplicate test driver", driver: "mem", factory: f, wantMsg: "mlog: Register called twice for driver mem"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.PanicsWithValue(t, tt.wantMsg, func() { Register(tt.driver, tt.factory) })
		})
	}
	assert.NotContains(t, Drivers(), "nil-factory")
}

func TestDrivers(t *testing.T) {
	got := Drivers()
	assert.Subset(t, got, []string{"console", "file", "mem"})
	assert.True(t, slices.IsSorted(got), "drivers not sorted: %v", got)
}
