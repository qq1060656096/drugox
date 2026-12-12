package mconfig

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mapLookup 把 map 包装成 lookup 函数。
func mapLookup(env map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	}
}

func TestExpand(t *testing.T) {
	lookup := mapLookup(map[string]string{
		"HOST":   "db",
		"EMPTY":  "",
		"DOLLAR": "$X ${HOST}",
		"DB_1":   "shop",
	})
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "no dollar", input: "abc", want: "abc"},
		{name: "variable", input: "${HOST}:3306", want: "db:3306"},
		{name: "repeated variable", input: "${HOST}-${HOST}", want: "db-db"},
		{name: "empty variable", input: "a${EMPTY}b", want: "ab"},
		{name: "default not used", input: "${HOST:-x}", want: "db"},
		{name: "default when unset", input: "${NOPE:-x}", want: "x"},
		{name: "default when empty", input: "${EMPTY:-x}", want: "x"},
		{name: "empty default", input: "a${NOPE:-}b", want: "ab"},
		{name: "default with colon and dollar", input: "${NOPE:-a: b$c}", want: "a: b$c"},
		{name: "double dollar", input: "pa$$word", want: "pa$word"},
		{name: "escaped reference", input: "$${HOST}", want: "${HOST}"},
		{name: "lone dollar", input: "pa$word", want: "pa$word"},
		{name: "trailing dollar", input: "abc$", want: "abc$"},
		{name: "name with digits", input: "${DB_1}", want: "shop"},
		{name: "invalid name", input: "${1A}", want: "${1A}"},
		{name: "empty braces", input: "${}", want: "${}"},
		{name: "unterminated", input: "${HOST", want: "${HOST"},
		{name: "dollar then reference", input: "$${HOST}$", want: "${HOST}$"},
		{name: "value not expanded again", input: "${DOLLAR}", want: "$X ${HOST}"},
		{name: "non ascii", input: "密码${HOST}", want: "密码db"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Expand(tt.input, lookup)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestExpandMissing(t *testing.T) {
	lookup := mapLookup(map[string]string{"SET": "1"})
	tests := []struct {
		name    string
		input   string
		wantErr string
	}{
		{name: "one", input: "${A}", wantErr: "mconfig: missing environment variables: A"},
		{name: "all reported sorted and unique", input: "${B}${SET}${A}${B}", wantErr: "mconfig: missing environment variables: A, B"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Expand(tt.input, lookup)
			require.ErrorIs(t, err, ErrMissingEnv)
			assert.EqualError(t, err, tt.wantErr)
			assert.Empty(t, got)
		})
	}
}

func TestExpanderValue(t *testing.T) {
	tests := []struct {
		name  string
		input any
		want  any
	}{
		{name: "string", input: "${HOST}", want: "db"},
		{name: "non string untouched", input: 3600, want: 3600},
		{name: "nil", input: nil, want: nil},
		{name: "string slice", input: []string{"${HOST}", "x"}, want: []string{"db", "x"}},
		{
			name:  "nested map and list",
			input: map[string]any{"a": []any{"${HOST}", 1, map[string]any{"b": "${HOST}:${PORT:-3306}"}}, "c": true},
			want:  map[string]any{"a": []any{"db", 1, map[string]any{"b": "db:3306"}}, "c": true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := expander{lookup: mapLookup(map[string]string{"HOST": "db"})}
			assert.Equal(t, tt.want, e.value(tt.input))
			assert.NoError(t, e.err())
		})
	}
}
