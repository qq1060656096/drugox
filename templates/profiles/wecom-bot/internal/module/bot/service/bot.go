package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mqueue"
)

// responseTTL 是企业微信规定的 response_url 多久后失效。
const responseTTL = time.Hour

// ErrExpired 表示问题在队列里等得太久，response_url 已经失效，没法回答了。
var ErrExpired = errors.New("bot: response_url has expired")

// Question 是用户的一个问题，也是 topic bot.question 的消息的内容（JSON）。
type Question struct {
	MsgID       string    `json:"msg_id"`       // 企业微信的消息 ID，写日志用
	Text        string    `json:"text"`         // 问题
	ResponseURL string    `json:"response_url"` // 把回答发到这里
	AskedAt     time.Time `json:"asked_at"`     // 收到问题的时间
}

// AskQuestionInput 是 AskQuestion 的输入。
type AskQuestionInput struct {
	Question string
	Progress io.Writer // CLI 执行的过程写到这里，为 nil 时丢掉
}

// AskQuestionOutput 是 AskQuestion 的输出。
type AskQuestionOutput struct {
	Answer string
}

// SubmitQuestionInput 是 SubmitQuestion 的输入：用户在企业微信里发的一条消息。
type SubmitQuestionInput struct {
	ChatID      string // 会话：群 ID，单聊是用户 ID
	MsgID       string
	Text        string
	ResponseURL string
}

// Agent 执行一次 agent CLI，正式运行时是 *iagent.Runner。
type Agent interface {
	Run(ctx context.Context, prompt string, stderr io.Writer) (string, error)
}

// Producer 是发送消息用的生产者，正式运行时是 *mqueue.Producer。
type Producer interface {
	Send(ctx context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error)
}

// ReplyFunc 把回答 markdown 发到 responseURL，正式运行时是 iwecom.Reply。
type ReplyFunc func(ctx context.Context, responseURL, markdown string) error

// BotService 是机器人的应用层，在模块的 Boot 里创建，交给 entry 包的命令和消费者使用。
type BotService struct {
	instructions string
	agent        Agent
	producer     Producer
	topic        string
	reply        ReplyFunc
	log          *slog.Logger
}

// NewBotService 返回用 agent 回答问题的 BotService：每个问题前面加上 instructions，用生产者 p 发到 topic，用 reply 回答。
func NewBotService(instructions string, agent Agent, p Producer, topic string, reply ReplyFunc, log *slog.Logger) *BotService {
	return &BotService{instructions: instructions, agent: agent, producer: p, topic: topic, reply: reply, log: log}
}

// AskQuestion 执行一次 agent CLI，返回它的回答，一般要几十秒。
func (s *BotService) AskQuestion(ctx context.Context, in *AskQuestionInput) (*AskQuestionOutput, error) {
	answer, err := s.agent.Run(ctx, s.instructions+"\n\n# Question\n\n"+in.Question, in.Progress)
	if err != nil {
		return nil, err
	}
	return &AskQuestionOutput{Answer: answer}, nil
}

// SubmitQuestion 把一个问题发到队列，返回时消息已经持久化。key 是会话：同一个会话的问题按顺序回答。
func (s *BotService) SubmitQuestion(ctx context.Context, in *SubmitQuestionInput) error {
	return s.SubmitQuestions(ctx, []SubmitQuestionInput{*in})[0]
}

// SubmitQuestions 按会话保序发送，返回值按输入顺序逐条对应。无效的问题不影响其他问题。
// 发送失败时后端可能已收到部分消息，这里不自动重发，也不向用户确认成功。
func (s *BotService) SubmitQuestions(ctx context.Context, inputs []SubmitQuestionInput) []error {
	errs := make([]error, len(inputs))
	msgs := make([]mqueue.Message, 0, len(inputs))
	now := time.Now()
	for j, in := range inputs {
		if in.ResponseURL == "" {
			errs[j] = errors.New("bot: the message has no response_url, there is no way to answer it")
			continue
		}
		value, err := json.Marshal(Question{MsgID: in.MsgID, Text: in.Text, ResponseURL: in.ResponseURL, AskedAt: now})
		if err != nil {
			errs[j] = err
			continue
		}
		if len(in.ChatID)+len(value) > mqueue.MaxMessageBytes {
			errs[j] = mqueue.ErrMessageTooLarge
			continue
		}
		msgs = append(msgs, mqueue.Message{Key: in.ChatID, Value: value})
	}
	if len(msgs) == 0 {
		return errs
	}
	if _, err := s.producer.Send(ctx, s.topic, msgs...); err != nil {
		for j := range errs {
			if errs[j] == nil {
				errs[j] = fmt.Errorf("bot: send: %w", err)
			}
		}
	}
	return errs
}

// HandleQuestion 回答队列里的一个问题 q。CLI 出错时告诉用户暂时答不了，不算失败；
// 回答发不出去时返回错误，由队列按配置重试，重试时会重新执行 CLI。
func (s *BotService) HandleQuestion(ctx context.Context, q *Question) error {
	if time.Since(q.AskedAt) > responseTTL {
		return ErrExpired
	}
	var answer string
	out, err := s.AskQuestion(ctx, &AskQuestionInput{Question: q.Text})
	if err == nil {
		answer = out.Answer
	} else {
		s.log.ErrorContext(ctx, "agent failed", slog.String("msg_id", q.MsgID), mlog.Err(err))
		answer = mlang.T(ctx, "Unable to answer right now, please try again later")
	}
	if err := s.reply(ctx, q.ResponseURL, answer); err != nil {
		return err
	}
	s.log.InfoContext(ctx, "reply sent", slog.String("msg_id", q.MsgID), slog.Duration("waited", time.Since(q.AskedAt)))
	return nil
}
