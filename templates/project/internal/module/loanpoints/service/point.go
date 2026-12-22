package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/qq1060656096/drugox/mvalid"
)

const (
	maxReplyBytes   = 64 << 10 // 最多读多少字节接口的响应
	maxExcerptBytes = 512      // 错误信息里最多带多少字节响应
)

// ErrRejected 表示接口明确拒绝了请求的内容，原样再调也不会成功。
var ErrRejected = errors.New("loanpoints: rejected by the points api")

// Config 是 config/config.yaml 的 loanpoints 段。
type Config struct {
	// URL 是积分接口的完整地址，必填。
	URL string `mapstructure:"url"`
	// Token 不为空时放进请求头 Authorization: Bearer <token>。
	Token string `mapstructure:"token"`
}

// LoanReturnedEvent 是老系统的还书消息，只声明用得到的字段，其他字段忽略。
type LoanReturnedEvent struct {
	LoanID string `json:"loan_id" validate:"required"`
	Reader string `json:"reader" validate:"required"`
}

// addPointsRequest 是积分接口的请求。
type addPointsRequest struct {
	LoanID string `json:"loan_id"` // 接口按它去重
	Reader string `json:"reader"`
}

// PointService 调用老系统的积分接口，在模块的 Boot 里创建，可以并发使用。
type PointService struct {
	cfg    Config
	client *http.Client
}

// NewPointService 创建 PointService，地址不对时返回错误，应用启动失败。
func NewPointService(cfg Config) (*PointService, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("loanpoints.url: invalid url %q", cfg.URL)
	}
	return &PointService{cfg: cfg, client: &http.Client{
		// 不跟随跳转：登录失效时老系统常常跳到登录页，跟过去拿到的 200 会被当成处理成功
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// HandleLoanReturned 处理一条还书消息：调用积分接口给读者加分，返回 nil 才算处理成功。同一条消息可能处理多次，
// 由接口按 loan_id 去重。超时由 ctx 决定，就是消费组的 handle_timeout。
//
// 状态码 2xx 并且响应是 {"code":0} 才是成功。消息缺字段时返回 *mvalid.Error，400、413、422 返回 ErrRejected，
// 这两种再试也没用；其他情况（连不上、超时、跳转、401、404、5xx、code 不为 0）修好接口或配置后会恢复，返回普通错误，
// 由队列重试。
func (s *PointService) HandleLoanReturned(ctx context.Context, ev *LoanReturnedEvent) error {
	if err := mvalid.Validate(ctx, ev); err != nil {
		return err
	}
	body, err := json.Marshal(addPointsRequest{LoanID: ev.LoanID, Reader: ev.Reader})
	if err != nil {
		return err
	}
	status, reply, err := s.post(ctx, body)
	if err != nil {
		return err
	}
	switch {
	case status == http.StatusBadRequest, status == http.StatusRequestEntityTooLarge, status == http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: status %d: %s", ErrRejected, status, excerpt(reply))
	case status < 200 || status > 299:
		return fmt.Errorf("loanpoints: points api status %d: %s", status, excerpt(reply))
	}
	var result struct {
		Code *int `json:"code"`
	}
	if err := json.Unmarshal(reply, &result); err != nil || result.Code == nil {
		return fmt.Errorf("loanpoints: unexpected points api reply: %s", excerpt(reply))
	}
	if *result.Code != 0 {
		return fmt.Errorf("loanpoints: points api code %d: %s", *result.Code, excerpt(reply))
	}
	return nil
}

// post 把 body 发给积分接口，返回状态码和响应体。
func (s *PointService) post(ctx context.Context, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.URL, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if s.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+s.cfg.Token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("loanpoints: call points api: %w", err)
	}
	defer resp.Body.Close()
	reply, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes))
	if err != nil {
		return 0, nil, fmt.Errorf("loanpoints: read points api reply: %w", err)
	}
	return resp.StatusCode, reply, nil
}

// excerpt 返回响应的开头，放进错误信息。
func excerpt(reply []byte) string {
	return string(bytes.ToValidUTF8(reply[:min(len(reply), maxExcerptBytes)], nil))
}
