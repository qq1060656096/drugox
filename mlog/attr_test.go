package mlog

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErr(t *testing.T) {
	pathErr := &fs.PathError{Op: "open", Path: "a.txt", Err: fs.ErrNotExist}
	tests := []struct {
		name     string
		err      error
		wantType string
	}{
		{name: "plain", err: errors.New("boom"), wantType: "*errors.errorString"},
		{name: "typed", err: pathErr, wantType: "*fs.PathError"},
		{name: "skips fmt wrapping", err: fmt.Errorf("load: %w", fmt.Errorf("read: %w", pathErr)), wantType: "*fs.PathError"},
		{name: "joined", err: errors.Join(pathErr, errors.New("b")), wantType: "*errors.joinError"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Err(tt.err)

			want := slog.Group("error", slog.String("msg", tt.err.Error()), slog.String("type", tt.wantType))
			assert.True(t, want.Equal(got), "got %v, want %v", got, want)
		})
	}
}

func TestErrNil(t *testing.T) {
	assert.True(t, Err(nil).Equal(slog.Attr{}))
}

func TestRecovered(t *testing.T) {
	var got slog.Attr
	func() {
		defer func() {
			got = Recovered(recover())
		}()
		panic(errors.New("boom"))
	}()

	require.Equal(t, "panic", got.Key)
	attrs := map[string]string{}
	for _, a := range got.Value.Group() {
		attrs[a.Key] = a.Value.String()
	}
	assert.Equal(t, "boom", attrs["value"])
	assert.Equal(t, "*errors.errorString", attrs["type"])
	assert.Contains(t, attrs["stack"], "TestRecovered")
}
