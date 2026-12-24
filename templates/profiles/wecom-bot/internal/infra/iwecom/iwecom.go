package iwecom

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
)

var (
	// ErrKicked 表示同一个机器人在别处建了新连接，这条连接被企业微信断开了。
	ErrKicked = errors.New("iwecom: kicked by a new connection of the same bot")
	// ErrDisconnected 表示现在没有连上企业微信，消息没有发出去。
	ErrDisconnected = errors.New("iwecom: not connected")
)

// APIError 是企业微信返回的错误。
type APIError struct {
	// Code 是错误码，即回执里的 errcode。
	Code int
	// Msg 是错误说明，即回执里的 errmsg。
	Msg string
}

// Error 返回错误码和错误说明。
func (e *APIError) Error() string {
	return fmt.Sprintf("iwecom: errcode %d: %s", e.Code, e.Msg)
}

// Config 是连接企业微信要用的配置。
type Config struct {
	// URL 是长连接的地址，如 wss://openws.work.weixin.qq.com。
	URL string
	// BotID 是智能机器人的 BotID。
	BotID string
	// Secret 是智能机器人长连接的 Secret。
	Secret string
}

// Message 是用户发给机器人的一条消息。
type Message struct {
	// ReqID 是这条消息的请求 ID，回复时传给 ReplyStream。
	ReqID string
	// MsgID 是消息 ID，用来认出重复收到的消息。
	MsgID string
	// ChatID 是群 ID，单聊时为空。
	ChatID string
	// ChatType 是会话类型：single 是单聊，group 是群聊。
	ChatType string
	// UserID 是发消息的人的用户 ID。
	UserID string
	// Type 是消息类型，如 text、voice、image。
	Type string
	// Text 是消息的文字：text 是原文，语音是企业微信转好的文字，其他类型为空。
	Text string
}

// Client 是一个智能机器人的长连接客户端，用 New 创建。
type Client struct {
	cfg Config
	log *slog.Logger
}

// New 按 cfg 创建 Client，这时还不连接，见 Run。日志写到 log。
func New(cfg Config, log *slog.Logger) (*Client, error) {
	return &Client{cfg: cfg, log: log}, nil
}

// Run 连上企业微信，收到的每条用户消息都交给 handle，直到 ctx 取消或者被新连接踢掉。
func (c *Client) Run(ctx context.Context, handle func(ctx context.Context, m *Message)) error {
	return errors.New("iwecom: run is not implemented")
}

// ReplyStream 回复 reqID 对应的那条消息。content 是全文：同一个 streamID 再发一次就刷新上一次的内容，
// finish 为 true 时表示答完了，之后不能再刷新。
func (c *Client) ReplyStream(ctx context.Context, reqID, streamID, content string, finish bool) error {
	return errors.New("iwecom: reply is not implemented")
}
