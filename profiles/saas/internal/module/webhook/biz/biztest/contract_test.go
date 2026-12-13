package biztest

import (
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/biz"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestQueueReceiptsAndFailures(t *testing.T) {
	ctx := t.Context()
	q := &Queue{}
	first := biz.Event{Source: "first"}
	second := biz.Event{Source: "second"}
	receipt, err := q.Publish(ctx, first)
	require.NoError(t, err)
	require.Equal(t, biz.Receipt{Position: "0"}, receipt)
	q.Fail = true
	_, err = q.Publish(ctx, second)
	require.ErrorIs(t, err, ErrQueue)
	q.Fail = false
	receipt, err = q.Publish(ctx, second)
	require.NoError(t, err)
	require.Equal(t, biz.Receipt{Position: "1"}, receipt)
	got := q.Events()
	require.Equal(t, []biz.Event{first, second}, got)
	got[0] = second
	require.Equal(t, first, q.Events()[0])
}
