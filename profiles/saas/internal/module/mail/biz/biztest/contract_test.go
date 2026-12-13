package biztest

import (
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestQueueReceiptsAndFailures(t *testing.T) {
	ctx := t.Context()
	q := &Queue{}
	first := biz.Mail{Subject: "first"}
	second := biz.Mail{Subject: "second"}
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
	got := q.Mails()
	require.Equal(t, []biz.Mail{first, second}, got)
	got[0] = second
	require.Equal(t, first, q.Mails()[0])
}
func TestMailerRecordsOnlySuccessfulSends(t *testing.T) {
	m := &Mailer{Fail: true}
	mail := biz.Mail{Subject: "hello"}
	require.ErrorIs(t, m.Send(t.Context(), mail), ErrMailer)
	require.Empty(t, m.Sent())
	m.Fail = false
	require.NoError(t, m.Send(t.Context(), mail))
	got := m.Sent()
	require.Equal(t, []biz.Mail{mail}, got)
	got[0] = biz.Mail{}
	require.Equal(t, mail, m.Sent()[0])
}
