package decodehook

import (
	"testing"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDuration(t *testing.T) {
	type config struct {
		Timeout time.Duration  `mapstructure:"timeout"`
		TTL     *time.Duration `mapstructure:"ttl"`
		Seconds int            `mapstructure:"seconds"`
	}
	decode := func(in map[string]any) (config, error) {
		var cfg config
		d, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{DecodeHook: Duration(), WeaklyTypedInput: true, Result: &cfg})
		require.NoError(t, err)
		err = d.Decode(in)
		return cfg, err
	}

	for _, v := range []any{0, "0", "0s", 0.0} {
		cfg, err := decode(map[string]any{"timeout": v, "ttl": v, "seconds": 30})
		require.NoError(t, err)
		assert.Zero(t, cfg.Timeout)
		assert.Zero(t, *cfg.TTL)
		assert.Equal(t, 30, cfg.Seconds, "integer fields are not durations")
	}
	cfg, err := decode(map[string]any{"timeout": "1m30s", "ttl": 2 * time.Hour})
	require.NoError(t, err)
	assert.Equal(t, 90*time.Second, cfg.Timeout)
	assert.Equal(t, 2*time.Hour, *cfg.TTL)

	for _, v := range []any{30, int64(-1), uint(30), 1.5, "30", "-1"} {
		for _, key := range []string{"timeout", "ttl"} {
			_, err := decode(map[string]any{key: v})
			assert.ErrorContains(t, err, "has no unit, write it with one, such as 30s or 24h", "%s: %v", key, v)
		}
	}
	_, err = decode(map[string]any{"timeout": "soon"})
	assert.ErrorContains(t, err, "invalid duration")
}
