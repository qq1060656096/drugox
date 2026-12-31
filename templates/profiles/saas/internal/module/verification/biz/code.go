package biz

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/icontact"
)

// PurposeRegister 是验证码的用途：注册租户，现在只开放这一种。取值和表 verification_code 的 purpose 列一致；
// 开放别的用途时在这里加常量，再改 SendCodeParams.Purpose 的 validate 标签。
const PurposeRegister int8 = 1

// 验证码的规则。
const (
	// CodeDigits 是验证码的位数，每一位都是数字。
	CodeDigits = 6
	// CodeTTL 是验证码发出后多久过期。
	CodeTTL = 10 * time.Minute
	// SendInterval 是同一个号两次发验证码最少隔多久，不分用途。
	SendInterval = 60 * time.Second
	// MaxFails 是一条验证码最多错几次，到了就作废，填对也不认。
	MaxFails = 5
)

// 字段错误里的规则名（mvalid.FieldError 的 Rule），是 validate 标签写不了、本模块自己检查的两种。
const (
	ruleMobile = "mobile" // 不是合格的手机号
	ruleRegion = "region" // 这个地区的手机号还发不了
)

var (
	// ErrNotFound 表示没有这样的验证码，CodeRepo 的实现找不到时返回它。
	ErrNotFound = errors.New("verification: not found")
	// ErrTooFrequent 表示这个号刚发过验证码，还没隔够 SendInterval。CodeRepo.Save 的实现也返回它。
	ErrTooFrequent = errors.New("verification: sent too frequently")
	// ErrInvalidCode 表示验证码不对、过期了、用掉了，或者错了太多次，不说是哪一种。
	// CheckCode 和 ConsumeCode 返回的都是它。
	ErrInvalidCode = errors.New("verification: code invalid or expired")
)

// Code 是一条验证码。里面没有验证码的原文，只有哈希。新的验证码用 NewCode 造。
type Code struct {
	// ID 是验证码 ID，保存时由 CodeRepo 填上。
	ID uint64
	// ContactType 是发给谁的类型：icontact.Mobile 或 icontact.Email，现在只有手机号。
	ContactType int8
	// Contact 是发给谁：整理过的手机号。
	Contact string
	// Purpose 是用途，如 PurposeRegister。一种用途的验证码不能拿去做另一种。
	Purpose int8
	// CodeHash 是验证码的 SHA-256，十六进制小写。
	CodeHash string
	// FailCount 是错了几次，到 MaxFails 次作废。
	FailCount int
	// ExpiresAt 是过期时间，发出后 CodeTTL。
	ExpiresAt time.Time
	// UsedAt 是用掉的时间，nil 表示还没用。
	UsedAt *time.Time
	// CreatedAt 是发出的时间，SendInterval 从它算起。
	CreatedAt time.Time
}

// SendCodeParams 是 NewCode 和 CodeUsecase.PrepareCode 的参数。json 标签名是校验错误里的字段名，和 HTTP 请求体的一样。
type SendCodeParams struct {
	// Mobile 是手机号，可以带空格、横线、+86，境外的写加号和区号。由 icontact 整理和检查，不写 validate 标签。
	Mobile string `json:"mobile"`
	// Purpose 是用途，只能是 1（PurposeRegister）。
	Purpose int `json:"purpose" validate:"oneof=1"`
}

// NewCode 按 p 造一条在 now 发出的新验证码：整理手机号，生成验证码，算好哈希和过期时间。
// plain 是验证码的原文，只能交给 Sender，不能存、不能返回给调用方。返回的 Code 还没有 ID，由 CodeRepo 保存时填上。
// 手机号、用途不对时返回 *mvalid.Error，有问题的项一次都列出来，提示语用 ctx 里的语言翻译。
func NewCode(ctx context.Context, p SendCodeParams, now time.Time) (c *Code, plain string, err error) {
	var fields []mvalid.FieldError
	mobile, err := icontact.Normalize(icontact.Mobile, p.Mobile)
	if err != nil {
		fields = append(fields, invalidMobile(ctx))
	}
	if err := mvalid.Validate(ctx, p); err != nil {
		var ve *mvalid.Error
		if !errors.As(err, &ve) {
			return nil, "", err
		}
		fields = append(fields, ve.Fields...)
	}
	if len(fields) > 0 {
		return nil, "", &mvalid.Error{Fields: fields}
	}
	if plain, err = generateCode(); err != nil {
		return nil, "", err
	}
	return &Code{
		ContactType: icontact.Mobile,
		Contact:     mobile,
		Purpose:     int8(p.Purpose),
		CodeHash:    hashCode(plain),
		ExpiresAt:   now.Add(CodeTTL),
		CreatedAt:   now,
	}, plain, nil
}

// CodeRepo 是验证码的存取接口（接口定义在使用方），data 包实现它。时间都由调用方给，实现不取当前时间。
type CodeRepo interface {
	// Consume 只在验证码未使用且未过期时标记为已使用。
	Consume(ctx context.Context, codeID uint64, now time.Time) error
	// Save 保存新验证码 c（NewCode 造的），返回填上 ID 的整条记录，不修改 c。
	// 号 c.Contact 上一条的发出时间离 c.CreatedAt 不到 interval 时什么都不存，返回 ErrTooFrequent，不分用途。
	// 判断和保存是一个原子操作：同一个号同时来很多条，只存得下一条。interval 要大于 0。
	Save(ctx context.Context, c *Code, interval time.Duration) (*Code, error)
	// FindLatestByPurpose 返回号 contact、用途 purpose 最新的一条；一条都没有返回 ErrNotFound。
	FindLatestByPurpose(ctx context.Context, contact string, purpose int8) (*Code, error)
	// TakeAttempt 占验证码 id 的一次机会：没用掉、错的次数小于 maxFails 时把错的次数加一，ok 为 true；
	// 否则什么都不改，ok 为 false。判断和加一是一个原子操作：同时来很多次，占到的也不超过 maxFails 次。
	TakeAttempt(ctx context.Context, id uint64, maxFails int) (ok bool, err error)
	// ReturnAttempt 还回 TakeAttempt 占的那一次：错的次数减一，不会减到 0 以下。
	ReturnAttempt(ctx context.Context, id uint64) error
}

// Sender 把验证码发出去（接口定义在使用方），sms 包实现它。
type Sender interface {
	// Supports 报告号 contact 发不发得了，如没开放的境外手机号发不了。contact 是整理过的。
	Supports(contactType int8, contact string) bool
	// SendCode 把验证码的原文 code 发给号 contact，contact 是整理过的、Supports 说发得了的。
	SendCode(ctx context.Context, contactType int8, contact string, purpose int8, code string) error
}

// CodeUsecase 是验证码的业务规则：发验证码（PrepareCode、SaveCode、SendCode）、验验证码（CheckCode）。
// 校验和消费分开执行，只有消费步骤进入注册事务。
type CodeUsecase struct {
	repo   CodeRepo
	sender Sender
	clock  func() time.Time
}

// Option 是 NewCodeUsecase 的可选项。
type Option func(*CodeUsecase)

// WithClock 换掉取当前时间的时钟，测试用它拨时间；不给时用 time.Now。
func WithClock(now func() time.Time) Option {
	return func(uc *CodeUsecase) { uc.clock = now }
}

// NewCodeUsecase 创建 CodeUsecase：验证码存在 repo 里，用 sender 发出去。
func NewCodeUsecase(repo CodeRepo, sender Sender, opts ...Option) *CodeUsecase {
	uc := &CodeUsecase{repo: repo, sender: sender, clock: time.Now}
	for _, opt := range opts {
		opt(uc)
	}
	return uc
}

// now 返回时钟给的当前时间，换成 UTC、截到微秒：和表里时间列的精度一致，存进去的和之后读出来的相同。
func (uc *CodeUsecase) now() time.Time {
	return uc.clock().UTC().Truncate(time.Microsecond)
}

// PendingCode 是已校验、待保存和发送的验证码。明文只交给发送方。
type PendingCode struct {
	code  *Code
	plain string
}

// PrepareCode 校验手机号、用途和发送地区，生成验证码。
func (uc *CodeUsecase) PrepareCode(ctx context.Context, p SendCodeParams) (*PendingCode, error) {
	c, plain, err := NewCode(ctx, p, uc.now())
	if err != nil {
		return nil, err
	}
	if !uc.sender.Supports(c.ContactType, c.Contact) {
		return nil, &mvalid.Error{Fields: []mvalid.FieldError{{
			Field: "mobile", Rule: ruleRegion, Message: mlang.T(ctx, "Mobile numbers from this region are not supported yet"),
		}}}
	}
	return &PendingCode{code: c, plain: plain}, nil
}

// SaveCode 保存验证码，同一个手机号在 SendInterval 内只能保存一条。
func (uc *CodeUsecase) SaveCode(ctx context.Context, pending *PendingCode) error {
	_, err := uc.repo.Save(ctx, pending.code, SendInterval)
	return err
}

// SendCode 在保存成功后发送验证码。发送失败时仍需等满 SendInterval 才能重发。
func (uc *CodeUsecase) SendCode(ctx context.Context, pending *PendingCode) error {
	c := pending.code
	return uc.sender.SendCode(ctx, c.ContactType, c.Contact, c.Purpose, pending.plain)
}

// CheckCode 验 code 是不是手机号 mobile、用途 purpose 最新的一条验证码，对了返回这一条的 ID。
// 这时还没标成用掉：调用方在自己的事务里用 ConsumeCode 标，没标之前再验一次还能过。
//
// 不对一律返回 ErrInvalidCode，不说是哪一种：没发过、用掉了、过期了、错了 MaxFails 次，或者 code 对不上。
// mobile 不是合格的手机号时返回字段是 mobile 的 *mvalid.Error。
//
// 先占一次机会再比，对了才还回去：同时发来很多次猜测，也只有 MaxFails 次能比。占和还各自立即提交，
// 调用方先验验证码，再开写入事务，保证写入回滚不影响输错的次数。
func (uc *CodeUsecase) CheckCode(ctx context.Context, mobile string, purpose int8, code string) (id uint64, err error) {
	contact, err := icontact.Normalize(icontact.Mobile, mobile)
	if err != nil {
		return 0, &mvalid.Error{Fields: []mvalid.FieldError{invalidMobile(ctx)}}
	}
	c, err := uc.repo.FindLatestByPurpose(ctx, contact, purpose)
	if errors.Is(err, ErrNotFound) {
		return 0, ErrInvalidCode
	}
	if err != nil {
		return 0, err
	}
	if c.UsedAt != nil || !c.ExpiresAt.After(uc.now()) || c.FailCount >= MaxFails {
		return 0, ErrInvalidCode
	}
	// 读出来之后可能刚被用掉，或者被别的请求占满，所以占的时候再判断一次
	ok, err := uc.repo.TakeAttempt(ctx, c.ID, MaxFails)
	if err != nil {
		return 0, err
	}
	// 比的是两个哈希，用时不随内容变
	if !ok || subtle.ConstantTimeCompare([]byte(hashCode(code)), []byte(c.CodeHash)) != 1 {
		return 0, ErrInvalidCode
	}
	if err := uc.repo.ReturnAttempt(ctx, c.ID); err != nil {
		return 0, err
	}
	return c.ID, nil
}

// ConsumeCode 在注册事务中消费验证码，已过期或重复使用时返回 ErrInvalidCode。
func (uc *CodeUsecase) ConsumeCode(ctx context.Context, codeID uint64, now time.Time) error {
	return uc.repo.Consume(ctx, codeID, now)
}

// invalidMobile 返回手机号不合格的字段错误。
func invalidMobile(ctx context.Context) mvalid.FieldError {
	return mvalid.FieldError{Field: "mobile", Rule: ruleMobile, Message: mlang.T(ctx, "Invalid mobile number")}
}

// generateCode 用 crypto/rand 生成 CodeDigits 位的数字验证码，不够位数的前面补 0，如 004217。
func generateCode() (string, error) {
	// CodeDigits 位数字一共有 10 的 CodeDigits 次方个
	limit := new(big.Int).Exp(big.NewInt(10), big.NewInt(CodeDigits), nil)
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return "", fmt.Errorf("verification: generate code: %w", err)
	}
	return fmt.Sprintf("%0*d", CodeDigits, n.Int64()), nil
}

// hashCode 返回验证码 code 的 SHA-256，十六进制小写，库里存的就是它。
func hashCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}
