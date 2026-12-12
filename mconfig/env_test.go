package mconfig

import (
	"bufio"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseEnv(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  map[string]string
	}{
		{name: "empty", input: "", want: map[string]string{}},
		{name: "blank and comment lines", input: "\n  \n# comment\n   # indented comment\nA=1\n", want: map[string]string{"A": "1"}},
		{name: "key value", input: "A=1\nB=two", want: map[string]string{"A": "1", "B": "two"}},
		{name: "export", input: "export A=1\nexport\tB=2", want: map[string]string{"A": "1", "B": "2"}},
		{name: "key named export", input: "export=1", want: map[string]string{"export": "1"}},
		{name: "spaces around", input: "  A = hello world  ", want: map[string]string{"A": "hello world"}},
		{name: "empty value", input: "A=\nB=  ", want: map[string]string{"A": "", "B": ""}},
		{name: "value with equals", input: "A=a=b", want: map[string]string{"A": "a=b"}},
		{name: "later wins", input: "A=1\nA=2", want: map[string]string{"A": "2"}},
		{name: "crlf", input: "A=1\r\nB='x'\r\n", want: map[string]string{"A": "1", "B": "x"}},
		{name: "inline comment", input: "A=value # comment\nB=v\t# tab comment", want: map[string]string{"A": "value", "B": "v"}},
		{name: "hash without blank kept", input: "A=a#b", want: map[string]string{"A": "a#b"}},
		{name: "only comment after equals", input: "A= # comment", want: map[string]string{"A": ""}},
		{name: "dollar kept", input: "A=pa$word", want: map[string]string{"A": "pa$word"}},
		{name: "single quoted raw", input: `A='x #y \n "z"'`, want: map[string]string{"A": `x #y \n "z"`}},
		{name: "single quoted empty", input: "A=''", want: map[string]string{"A": ""}},
		{name: "double quoted escapes", input: `A="a\nb\t\"c\" \\d \x"`, want: map[string]string{"A": "a\nb\t\"c\" \\d \\x"}},
		{name: "double quoted carriage return", input: `A="a\rb"`, want: map[string]string{"A": "a\rb"}},
		{name: "double quoted hash kept", input: `A="x #y: z"`, want: map[string]string{"A": "x #y: z"}},
		{name: "comment after quoted", input: `A="x" # c` + "\nB='y'#c", want: map[string]string{"A": "x", "B": "y"}},
		{name: "spaces before quote", input: `A=  "x"`, want: map[string]string{"A": "x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseEnv(strings.NewReader(tt.input))
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParseEnvError(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr string
	}{
		{name: "missing equals", input: "A=1\nBAD\n", wantErr: `mconfig: parse env: line 2: missing "="`},
		{name: "invalid key", input: "A=1\n\n1A=2", wantErr: `mconfig: parse env: line 3: invalid key "1A"`},
		{name: "empty key", input: "=1", wantErr: `mconfig: parse env: line 1: invalid key ""`},
		{name: "key with space", input: "# c\nA B=1", wantErr: `mconfig: parse env: line 2: invalid key "A B"`},
		{name: "unterminated single quote", input: "A='x", wantErr: "mconfig: parse env: line 1: unterminated single-quoted value"},
		{name: "unterminated double quote", input: `A="x\"`, wantErr: "mconfig: parse env: line 1: unterminated double-quoted value"},
		{name: "garbage after quote", input: "A=1\nB=\"x\" y", wantErr: `mconfig: parse env: line 2: unexpected "y" after quoted value`},
		{name: "line too long", input: "A=" + strings.Repeat("x", bufio.MaxScanTokenSize), wantErr: "mconfig: parse env: bufio.Scanner: token too long"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseEnv(strings.NewReader(tt.input))
			require.EqualError(t, err, tt.wantErr)
			assert.Nil(t, got)
		})
	}
}
