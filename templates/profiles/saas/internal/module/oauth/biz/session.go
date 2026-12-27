package biz

import (
	"context"
	"time"
)

// SessionRepo 负责撤销指定账号的登录会话。
type SessionRepo interface {
	RevokeAccount(ctx context.Context, tenantID, accountID uint64, now time.Time) error
}

// SessionUsecase 管理账号的登录会话。
type SessionUsecase struct{ repo SessionRepo }

// NewSessionUsecase 创建会话用例。
func NewSessionUsecase(repo SessionRepo) *SessionUsecase { return &SessionUsecase{repo: repo} }

// RevokeAccount 在账号停用、重新启用或删除时撤销其全部登录会话。
func (uc *SessionUsecase) RevokeAccount(ctx context.Context, tenantID, accountID uint64, now time.Time) error {
	return uc.repo.RevokeAccount(ctx, tenantID, accountID, now)
}
