package service

import (
	"context"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
)

// SendCodeInput 是 SendCode 的输入。json 标签名是 HTTP 请求体的字段名，校验规则在 biz.SendCodeParams 上。
type SendCodeInput struct {
	// Mobile 是手机号，可以带空格、横线、+86，境外的写加号和区号。
	Mobile string `json:"mobile"`
	// Purpose 是用途，现在只开放 1（注册租户）。
	Purpose int `json:"purpose"`
}

// CodeService 是本模块的应用层，在模块的 Boot 里创建，交给 entry 包使用。
type CodeService struct {
	uc *biz.CodeUsecase
}

// NewCodeService 创建 CodeService。
func NewCodeService(uc *biz.CodeUsecase) *CodeService {
	return &CodeService{uc: uc}
}

// SendCode 给 in 里的手机号发一条验证码。只返回错误：验证码不能返回给调用方。
// in 不合法时返回 *mvalid.Error，这个号刚发过时返回 biz.ErrTooFrequent。
func (s *CodeService) SendCode(ctx context.Context, in *SendCodeInput) error {
	return iscope.Public.Use(ctx, func(ctx context.Context) error {
		return s.uc.SendCode(ctx, biz.SendCodeParams{Mobile: in.Mobile, Purpose: in.Purpose})
	})
}

// WithCodeSaveTransaction 给 CodeRepo 的 Save 加上公共库事务。
// 保存验证码和占用发送间隔一起提交，提交后才能发短信。
func WithCodeSaveTransaction(repo biz.CodeRepo) biz.CodeRepo {
	return &codeSaveTx{CodeRepo: repo}
}

type codeSaveTx struct {
	biz.CodeRepo
}

func (r *codeSaveTx) Save(ctx context.Context, code *biz.Code, interval time.Duration) (*biz.Code, error) {
	return iscope.Value(ctx, iscope.Public.Transaction, func(ctx context.Context) (*biz.Code, error) {
		return r.CodeRepo.Save(ctx, code, interval)
	})
}
