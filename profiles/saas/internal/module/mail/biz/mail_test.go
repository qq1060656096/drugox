package biz_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz/biztest"
)

var mail = biz.Mail{To: "gopher@example.com", Subject: "Hello", Body: "Hi"}

func TestSubmit(t *testing.T) {
	q, mailer := &biztest.Queue{}, &biztest.Mailer{}
	uc := biz.NewMailUsecase(q, mailer)

	r, err := uc.Submit(context.Background(), mail)
	require.NoError(t, err)
	assert.Equal(t, biz.Receipt{Partition: 0, Position: "0"}, r)
	assert.Equal(t, []biz.Mail{mail}, q.Mails())
	assert.Empty(t, mailer.Sent(), "submit only queues the mail")

	q.Fail = true
	_, err = uc.Submit(context.Background(), mail)
	require.ErrorIs(t, err, biztest.ErrQueue)
}

func TestDeliver(t *testing.T) {
	mailer := &biztest.Mailer{}
	uc := biz.NewMailUsecase(&biztest.Queue{}, mailer)

	m := mail
	m.ID = "mail_send-0-0"
	require.NoError(t, uc.Deliver(context.Background(), m))
	assert.Equal(t, []biz.Mail{m}, mailer.Sent())

	mailer.Fail = true
	require.ErrorIs(t, uc.Deliver(context.Background(), m), biztest.ErrMailer)
}
