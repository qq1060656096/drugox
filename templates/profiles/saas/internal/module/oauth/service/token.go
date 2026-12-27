package service

import (
	"context"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
)

// tokenTypeBearer 是 TokenOutput.TokenType 的值，固定是它。
const tokenTypeBearer = "Bearer"

// IssueTokenInput 是 IssueToken 的输入，json 标签名就是表单里的字段名。校验规则在 biz.IssueTokenParams 上。
type IssueTokenInput struct {
	// GrantType 是哪一种：password 是用密码登录，refresh_token 是续期。
	GrantType string `json:"grant_type"`
	// TenantCode 是租户编号，登录时必填，不分大小写。
	TenantCode string `json:"tenant_code"`
	// Username 是登录名，登录时必填；是手机号时可以带空格、横线、+86。
	Username string `json:"username"`
	// Password 是密码，登录时必填。
	Password string `json:"password"`
	// RefreshToken 是上次拿到的 refresh token，续期时必填。
	RefreshToken string `json:"refresh_token"`
}

// RevokeInput 是 Revoke 的输入，json 标签名就是表单里的字段名。校验规则在 biz.RevokeParams 上。
type RevokeInput struct {
	// Token 是要退出的那次登录的 refresh token，必填。
	Token string `json:"token"`
}

// TokenOutput 是登录、续期成功时返回给调用方的一对 token。字段名是 OAuth 2.0 规定的（RFC 6749 第 5.1 节）。
type TokenOutput struct {
	// AccessToken 是 access token，调别的接口时放在请求头 Authorization: Bearer 后面。
	AccessToken string `json:"access_token"`
	// TokenType 固定是 Bearer。
	TokenType string `json:"token_type"`
	// ExpiresIn 是 access token 还有多少秒过期。
	ExpiresIn int `json:"expires_in"`
	// RefreshToken 是 refresh token，下次续期、退出时带上；用过一次就换新的。
	RefreshToken string `json:"refresh_token"`
}

// toTokenOutput 把 biz.TokenPair 转成 TokenOutput。
func toTokenOutput(p *biz.TokenPair) *TokenOutput {
	return &TokenOutput{
		AccessToken:  p.AccessToken,
		TokenType:    tokenTypeBearer,
		ExpiresIn:    p.ExpiresIn,
		RefreshToken: p.RefreshToken,
	}
}

// TokenService 是登录模块的应用层，在模块的 Boot 里创建，交给 entry 包使用。
type TokenService struct {
	uc *biz.TokenUsecase
}

// NewTokenService 创建 TokenService。
func NewTokenService(uc *biz.TokenUsecase) *TokenService {
	return &TokenService{uc: uc}
}

// IssueToken 用密码登录，或者用 refresh token 续期，返回一对新的 token。是哪一种看 in.GrantType。
func (s *TokenService) IssueToken(ctx context.Context, in *IssueTokenInput) (*TokenOutput, error) {
	pair, err := iscope.Value(ctx, iscope.Public.Use, func(ctx context.Context) (*biz.TokenPair, error) {
		return s.uc.IssueToken(ctx, biz.IssueTokenParams{
			GrantType:    in.GrantType,
			TenantCode:   in.TenantCode,
			Username:     in.Username,
			Password:     in.Password,
			RefreshToken: in.RefreshToken,
		})
	})
	if err != nil {
		return nil, err
	}
	return toTokenOutput(pair), nil
}

// Revoke 退出 in.Token 所在的那次登录。token 不认识、过期了、已经作废了也算成功。
func (s *TokenService) Revoke(ctx context.Context, in *RevokeInput) error {
	return iscope.Public.Use(ctx, func(ctx context.Context) error {
		return s.uc.Revoke(ctx, biz.RevokeParams{Token: in.Token})
	})
}

// WithRotationTransaction 给 RefreshTokenRepo 的 Rotate 加上公共库事务。
// 只把旧令牌的使用和新令牌的插入放进事务，重放时作废令牌链要单独提交。
func WithRotationTransaction(repo biz.RefreshTokenRepo) biz.RefreshTokenRepo {
	return &rotationTx{RefreshTokenRepo: repo}
}

type rotationTx struct {
	biz.RefreshTokenRepo
}

func (r *rotationTx) Rotate(ctx context.Context, oldID uint64, now time.Time, grace time.Duration, next *biz.RefreshToken) (*biz.RefreshToken, error) {
	return iscope.Value(ctx, iscope.Public.Transaction, func(ctx context.Context) (*biz.RefreshToken, error) {
		return r.RefreshTokenRepo.Rotate(ctx, oldID, now, grace, next)
	})
}
