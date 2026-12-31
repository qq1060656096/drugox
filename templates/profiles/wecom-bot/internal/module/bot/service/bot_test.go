package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

// fake 同时是假的 CLI、生产者和企业微信：记下收到的提示、消息和回答，各自的 err 不为空时出错。
type fake struct {
	sends                           int
	prompt, answer                  string
	sent                            []mqueue.Message
	replies                         map[string]string // response_url → 回答
	agentErr, producerErr, replyErr error
}

func (f *fake) Run(_ context.Context, prompt string, _ io.Writer) (string, error) {
	f.prompt = prompt
	return f.answer, f.agentErr
}

func (f *fake) Send(_ context.Context, _ string, msgs ...mqueue.Message) ([]mqueue.SendResult, error) {
	f.sends++
	f.sent = append(f.sent, msgs...)
	return nil, f.producerErr
}

func (f *fake) reply(_ context.Context, responseURL, markdown string) error {
	if f.replyErr == nil {
		f.replies[responseURL] = markdown
	}
	return f.replyErr
}

// newFake 返回 fake 和用它的 BotService。
func newFake() (*fake, *BotService) {
	f := &fake{answer: "5 books", replies: map[string]string{}}
	return f, NewBotService("Be brief.", f, f, "bot.question", f.reply, slog.New(slog.DiscardHandler))
}

// TestQuestionScenario 检查一个问题从提交到回答：消息的 key 是会话，提示里有要求和问题，回答发到这个问题的 response_url。
func TestQuestionScenario(t *testing.T) {
	f, s := newFake()
	require.NoError(t, s.SubmitQuestion(t.Context(), &SubmitQuestionInput{ChatID: "G1", MsgID: "m1", Text: "How many?", ResponseURL: "https://reply"}))
	require.Len(t, f.sent, 1)
	assert.Equal(t, "G1", f.sent[0].Key, "the questions of a chat are answered in order")
	assert.Empty(t, f.prompt, "submitting does not run the agent")

	var q Question
	require.NoError(t, json.Unmarshal(f.sent[0].Value, &q))
	require.NoError(t, s.HandleQuestion(t.Context(), &q))
	assert.Equal(t, "Be brief.\n\n# Question\n\nHow many?", f.prompt)
	assert.Equal(t, map[string]string{"https://reply": "5 books"}, f.replies)
}

// TestSubmitFailures 检查没有 response_url、队列出错时返回错误。
func TestSubmitFailures(t *testing.T) {
	f, s := newFake()
	require.ErrorContains(t, s.SubmitQuestion(t.Context(), &SubmitQuestionInput{Text: "How many?"}), "response_url")
	assert.Empty(t, f.sent)
	f.producerErr = errors.New("queue down")
	require.ErrorIs(t, s.SubmitQuestion(t.Context(), &SubmitQuestionInput{Text: "How many?", ResponseURL: "https://reply"}), f.producerErr)
}

// TestHandleFailures 检查 CLI 出错时告诉用户暂时答不了，不把原因发给用户；过期的问题不执行 CLI；回答发不出去时返回错误。
func TestHandleFailures(t *testing.T) {
	f, s := newFake()
	f.agentErr = errors.New("exit status 1")
	require.NoError(t, s.HandleQuestion(t.Context(), &Question{Text: "How many?", ResponseURL: "https://reply", AskedAt: time.Now()}))
	assert.Equal(t, map[string]string{"https://reply": "Unable to answer right now, please try again later"}, f.replies)

	f, s = newFake()
	f.replyErr = errors.New("network down")
	require.ErrorIs(t, s.HandleQuestion(t.Context(), &Question{Text: "How many?", ResponseURL: "https://reply", AskedAt: time.Now()}), f.replyErr)

	f, s = newFake()
	require.ErrorIs(t, s.HandleQuestion(t.Context(), &Question{Text: "How many?", AskedAt: time.Now().Add(-responseTTL - time.Minute)}), ErrExpired)
	assert.Empty(t, f.prompt)
}

// TestSubmitQuestions 检查混合批次保序，错误只返回给对应的问题，发送失败不重试。
func TestSubmitQuestions(t *testing.T) {
	f, s := newFake()
	in := []SubmitQuestionInput{
		{ChatID: "group", MsgID: "first", ResponseURL: "https://first"},
		{ChatID: "group", MsgID: "invalid"},
		{ChatID: "group", MsgID: "large", ResponseURL: "https://large", Text: strings.Repeat("x", mqueue.MaxMessageBytes)},
		{ChatID: "group", MsgID: "last", ResponseURL: "https://last"},
	}
	errs := s.SubmitQuestions(t.Context(), in)
	require.Len(t, errs, 4)
	require.NoError(t, errs[0])
	require.ErrorContains(t, errs[1], "response_url")
	require.ErrorIs(t, errs[2], mqueue.ErrMessageTooLarge)
	require.NoError(t, errs[3])
	require.Equal(t, 1, f.sends)
	require.Len(t, f.sent, 2)
	for j, id := range []string{"first", "last"} {
		var q Question
		require.NoError(t, json.Unmarshal(f.sent[j].Value, &q))
		assert.Equal(t, id, q.MsgID)
		assert.Equal(t, "group", f.sent[j].Key)
	}
	f.producerErr = errors.New("queue unavailable")
	errs = s.SubmitQuestions(t.Context(), in)
	require.ErrorIs(t, errs[0], f.producerErr)
	require.ErrorContains(t, errs[1], "response_url")
	require.ErrorIs(t, errs[2], mqueue.ErrMessageTooLarge)
	require.ErrorIs(t, errs[3], f.producerErr)
	s.SubmitQuestions(t.Context(), in[1:3])
	require.Equal(t, 2, f.sends)
}
