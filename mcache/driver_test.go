package mcache_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
)

func TestRegister(t *testing.T) {
	tests := []struct {
		name      string
		driver    string
		f         mcache.Factory
		wantPanic string
	}{
		{name: "nil Factory", driver: "nil_driver", f: nil, wantPanic: "mcache: Register factory is nil"},
		{
			name:      "duplicate name",
			driver:    sharedDriver,
			f:         func(map[string]any, mcache.Env) (mcache.Store, error) { return nil, nil },
			wantPanic: "mcache: Register called twice for driver shared",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.PanicsWithValue(t, tt.wantPanic, func() { mcache.Register(tt.driver, tt.f) })
		})
	}
	assert.NotContains(t, mcache.Drivers(), "nil_driver", "a panicking registration must not take effect")
}

func TestDrivers(t *testing.T) {
	got := mcache.Drivers()
	assert.Subset(t, got, []string{"memory", sharedDriver, spyDriver})
	assert.True(t, slices.IsSorted(got), "should be sorted: %v", got)
}

func TestDecodeOptions(t *testing.T) {
	type options struct {
		Size    int           `mapstructure:"size"`
		Timeout time.Duration `mapstructure:"timeout"`
		Name    string        `mapstructure:"name"`
	}
	tests := []struct {
		name    string
		in      map[string]any
		want    options
		wantErr string
	}{
		{name: "nil keeps defaults", in: nil, want: options{Size: 10}},
		{name: "native types", in: map[string]any{"size": 5, "timeout": "3s", "name": "a"}, want: options{Size: 5, Timeout: 3 * time.Second, Name: "a"}},
		{name: "strings are converted automatically", in: map[string]any{"size": "20"}, want: options{Size: 20}},
		{name: "unknown option", in: map[string]any{"sise": 5}, wantErr: "decode options: "},
		{name: "zero duration", in: map[string]any{"timeout": 0}, want: options{Size: 10}},
		{name: "duration without a unit", in: map[string]any{"timeout": 3}, wantErr: "timeout"},
		{name: "wrong type", in: map[string]any{"size": "many"}, wantErr: "decode options: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := options{Size: 10}
			err := mcache.DecodeOptions(tt.in, &got)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	t.Run("out is not a pointer", func(t *testing.T) {
		err := mcache.DecodeOptions(map[string]any{"size": 5}, options{})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "decode options: ", "the decoder cannot be created, nothing is decoded")
	})
}
