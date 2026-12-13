package entry

import (
	"errors"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/iotest"
)

func TestReceivePropagatesBodyReadError(t *testing.T) {
	want := errors.New("body interrupted")
	req := httptest.NewRequest(http.MethodPost, "/webhooks/source", iotest.ErrReader(want))
	err := NewHTTP(nil).receive(httptest.NewRecorder(), req)
	require.ErrorIs(t, err, want)
}
