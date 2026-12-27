package biz_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/icontact"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz/biztest"
)

const (
	// mobile 是测试用的手机号，整理过的。
	mobile = "13800000000"
	// purposeOther 是注册租户以外的一种用途，还没开放，只用来测“用途不一样”。
	purposeOther int8 = 2
)

// start 是测试的时钟开始的时刻。
var start = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

// register 是给 mobile 发注册验证码的参数。
var register = biz.SendCodeParams{Mobile: mobile, Purpose: int(biz.PurposeRegister)}

// fixture 是用替身组装的业务规则：内存里的仓储、记下验证码的 Sender、能拨的时钟。
type fixture struct {
	uc     *biz.CodeUsecase
	repo   *biztest.Repo
	sender *biztest.Sender
	clock  *biztest.Clock
}

// newFixture 组装一套 fixture，时钟停在 start。
func newFixture() *fixture {
	f := &fixture{repo: biztest.NewRepo(), sender: &biztest.Sender{}, clock: biztest.NewClock(start)}
	f.uc = biz.NewCodeUsecase(f.repo, f.sender, biz.WithClock(f.clock.Now))
	return f
}

// send 给 mobile 发一条注册用的验证码，返回 Sender 收到的原文。
func (f *fixture) send(t *testing.T) string {
	t.Helper()
	require.NoError(t, sendCode(f.uc, t.Context(), register))
	return f.sender.LastCode()
}

// check 验 mobile 注册用的验证码。
func (f *fixture) check(t *testing.T, code string) (uint64, error) {
	t.Helper()
	return f.uc.CheckCode(t.Context(), mobile, biz.PurposeRegister, code)
}

// wrongCode 返回一个和 code 不一样的验证码。
func wrongCode(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

// fieldErrors 要求 err 是 *mvalid.Error，返回里面的字段错误。ctx 里没有翻译器，提示语是英文原文。
func fieldErrors(t *testing.T, err error) []mvalid.FieldError {
	t.Helper()
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve)
	return ve.Fields
}

// TestSendCode 检查手机号整理过再存、再发；验证码是 6 位数字，只存它的 SHA-256，10 分钟过期。
func TestSendCode(t *testing.T) {
	for _, raw := range []string{"13800000000", "138 0000 0000", "+86 138-0000-0000"} {
		t.Run(raw, func(t *testing.T) {
			f := newFixture()
			require.NoError(t, sendCode(f.uc, t.Context(), biz.SendCodeParams{Mobile: raw, Purpose: 1}))
			code := f.sender.LastCode()
			assert.Regexp(t, `^[0-9]{6}$`, code)
			assert.Equal(t, []biztest.Message{{ContactType: icontact.Mobile, Contact: mobile, Purpose: biz.PurposeRegister, Code: code}}, f.sender.Sent())

			sum := sha256.Sum256([]byte(code))
			assert.Equal(t, []biz.Code{{
				ID:          1,
				ContactType: icontact.Mobile,
				Contact:     mobile,
				Purpose:     biz.PurposeRegister,
				CodeHash:    hex.EncodeToString(sum[:]),
				ExpiresAt:   start.Add(10 * time.Minute),
				CreatedAt:   start,
			}}, f.repo.All())
		})
	}
}

// TestSendCodeDigits 检查每次生成的都是 6 位数字：不够位数的前面补 0。
func TestSendCodeDigits(t *testing.T) {
	f := newFixture()
	for range 200 {
		assert.Regexp(t, `^[0-9]{6}$`, f.send(t))
		f.clock.Advance(biz.SendInterval)
	}
}

// TestSendCodeInvalid 检查手机号、用途不对时返回带字段名的错误，两样都不对时一次列出两项，不存也不发。
func TestSendCodeInvalid(t *testing.T) {
	mobileErr := mvalid.FieldError{Field: "mobile", Rule: "mobile", Message: "Invalid mobile number"}
	purposeErr := mvalid.FieldError{Field: "purpose", Rule: "oneof", Message: "purpose must be one of: 1"}
	for _, tt := range []struct {
		name   string
		params biz.SendCodeParams
		want   []mvalid.FieldError
	}{
		{"mobile missing", biz.SendCodeParams{Purpose: 1}, []mvalid.FieldError{mobileErr}},
		{"mobile too short", biz.SendCodeParams{Mobile: "1380000", Purpose: 1}, []mvalid.FieldError{mobileErr}},
		{"mobile is an email", biz.SendCodeParams{Mobile: "wang@example.com", Purpose: 1}, []mvalid.FieldError{mobileErr}},
		{"purpose missing", biz.SendCodeParams{Mobile: mobile}, []mvalid.FieldError{purposeErr}},
		{"purpose not open", biz.SendCodeParams{Mobile: mobile, Purpose: 2}, []mvalid.FieldError{purposeErr}},
		{"purpose out of range", biz.SendCodeParams{Mobile: mobile, Purpose: 257}, []mvalid.FieldError{purposeErr}},
		{"both", biz.SendCodeParams{Mobile: "abc", Purpose: 2}, []mvalid.FieldError{mobileErr, purposeErr}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			assert.Equal(t, tt.want, fieldErrors(t, sendCode(f.uc, t.Context(), tt.params)))
			assert.Empty(t, f.repo.All())
			assert.Empty(t, f.sender.Sent())
		})
	}
}

// TestSendCodeRegionNotSupported 检查 Sender 说这个号发不了时返回 mobile 的字段错误，不存也不发。
func TestSendCodeRegionNotSupported(t *testing.T) {
	f := newFixture()
	f.sender.Unsupported = true
	err := sendCode(f.uc, t.Context(), biz.SendCodeParams{Mobile: "+44 7911 123456", Purpose: 1})
	assert.Equal(t, []mvalid.FieldError{{
		Field: "mobile", Rule: "region", Message: "Mobile numbers from this region are not supported yet",
	}}, fieldErrors(t, err))
	assert.Empty(t, f.repo.All())
	assert.Empty(t, f.sender.Sent())
}

// TestSendCodeInterval 检查同一个号 60 秒内只能发一次，不分用途；别的号不受影响；到了 60 秒能再发。
func TestSendCodeInterval(t *testing.T) {
	f := newFixture()
	ctx := t.Context()
	// 库里已有一条别的用途的，刚发出
	_, err := f.repo.Save(ctx, &biz.Code{ContactType: icontact.Mobile, Contact: mobile, Purpose: purposeOther, CreatedAt: start}, biz.SendInterval)
	require.NoError(t, err)

	require.ErrorIs(t, sendCode(f.uc, ctx, register), biz.ErrTooFrequent, "whatever the purpose")
	f.clock.Advance(biz.SendInterval - time.Microsecond)
	require.ErrorIs(t, sendCode(f.uc, ctx, register), biz.ErrTooFrequent)
	assert.Len(t, f.repo.All(), 1, "nothing is stored")
	assert.Empty(t, f.sender.Sent(), "nothing is sent")
	require.NoError(t, sendCode(f.uc, ctx, biz.SendCodeParams{Mobile: "13900000000", Purpose: 1}), "another number is not limited")

	f.clock.Advance(time.Microsecond)
	require.NoError(t, sendCode(f.uc, ctx, register), "60 seconds later")
	require.ErrorIs(t, sendCode(f.uc, ctx, register), biz.ErrTooFrequent)
	assert.Len(t, f.repo.All(), 3)
}

// TestSendCodeSenderFails 检查发送失败时返回它的错误，那一条留着：60 秒内不能再发。
func TestSendCodeSenderFails(t *testing.T) {
	f := newFixture()
	errGateway := errors.New("sms gateway down")
	f.sender.Err = errGateway
	require.ErrorIs(t, sendCode(f.uc, t.Context(), register), errGateway)
	assert.Len(t, f.repo.All(), 1, "the row is kept")

	f.sender.Err = nil
	require.ErrorIs(t, sendCode(f.uc, t.Context(), register), biz.ErrTooFrequent)
}

// TestSendCodeStorageError 检查写库出错时原样返回，没存成就不发。
func TestSendCodeStorageError(t *testing.T) {
	f := newFixture()
	f.repo.FailOn = "save"
	require.ErrorIs(t, sendCode(f.uc, t.Context(), register), biztest.ErrStorage)
	assert.Empty(t, f.sender.Sent())
}

// TestSendCodeTime 检查存的时间是 UTC、截到微秒，时钟带时区和纳秒时也一样。
func TestSendCodeTime(t *testing.T) {
	local := time.Date(2026, 12, 24, 20, 0, 0, 123456789, time.FixedZone("UTC+8", 8*60*60))
	repo := biztest.NewRepo()
	uc := biz.NewCodeUsecase(repo, &biztest.Sender{}, biz.WithClock(func() time.Time { return local }))
	require.NoError(t, sendCode(uc, t.Context(), register))
	want := time.Date(2026, 12, 24, 12, 0, 0, 123456000, time.UTC)
	assert.Equal(t, want, repo.All()[0].CreatedAt)
	assert.Equal(t, want.Add(10*time.Minute), repo.All()[0].ExpiresAt)
}

// TestCheckCode 检查填对了返回这一条的 ID，占的那一次还回去了，而且没标成用掉：再验一次还过。手机号换个写法也认。
func TestCheckCode(t *testing.T) {
	f := newFixture()
	code := f.send(t)
	for _, raw := range []string{mobile, "+86 138-0000-0000"} {
		id, err := f.uc.CheckCode(t.Context(), raw, biz.PurposeRegister, code)
		require.NoError(t, err)
		assert.EqualValues(t, 1, id)
	}
	assert.Zero(t, f.repo.All()[0].FailCount, "the attempt is returned")
	assert.Nil(t, f.repo.All()[0].UsedAt, "checking does not consume the code")
}

// TestCheckCodeInvalidMobile 检查手机号不合格时返回 mobile 的字段错误。
func TestCheckCodeInvalidMobile(t *testing.T) {
	_, err := newFixture().uc.CheckCode(t.Context(), "1380000", biz.PurposeRegister, "123456")
	assert.Equal(t, []mvalid.FieldError{{Field: "mobile", Rule: "mobile", Message: "Invalid mobile number"}}, fieldErrors(t, err))
}

// TestCheckCodeWrong 检查填错一次记一次；错 5 次后填对也不行，也不再往上记。
func TestCheckCodeWrong(t *testing.T) {
	f := newFixture()
	code := f.send(t)
	for i := range biz.MaxFails {
		_, err := f.check(t, code)
		require.NoError(t, err, "still valid after %d wrong attempts", i)
		id, err := f.check(t, wrongCode(code))
		require.ErrorIs(t, err, biz.ErrInvalidCode)
		assert.Zero(t, id)
		assert.Equal(t, i+1, f.repo.All()[0].FailCount)
	}
	for _, c := range []string{code, wrongCode(code)} {
		_, err := f.check(t, c)
		require.ErrorIs(t, err, biz.ErrInvalidCode, "void after 5 wrong attempts")
	}
	assert.Equal(t, biz.MaxFails, f.repo.All()[0].FailCount, "a void code counts no more")
}

// TestCheckCodeRejected 检查没发过、过期、用掉了、用途不对、旧的一条，返回的都是同一个错误，也不记次数。
func TestCheckCodeRejected(t *testing.T) {
	for _, tt := range []struct {
		name  string
		check func(t *testing.T, f *fixture, code string) error
	}{
		{"never sent", func(t *testing.T, f *fixture, code string) error {
			_, err := f.uc.CheckCode(t.Context(), "13900000000", biz.PurposeRegister, code)
			return err
		}},
		{"another purpose", func(t *testing.T, f *fixture, code string) error {
			_, err := f.uc.CheckCode(t.Context(), mobile, purposeOther, code)
			return err
		}},
		{"expired", func(t *testing.T, f *fixture, code string) error {
			f.clock.Advance(biz.CodeTTL - time.Microsecond)
			_, err := f.check(t, code)
			require.NoError(t, err, "still valid right before it expires")
			f.clock.Advance(time.Microsecond)
			_, err = f.check(t, code)
			return err
		}},
		{"used", func(t *testing.T, f *fixture, code string) error {
			require.NoError(t, f.uc.ConsumeCode(t.Context(), 1, start))
			_, err := f.check(t, code)
			return err
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			code := f.send(t)
			require.Equal(t, biz.ErrInvalidCode, tt.check(t, f, code))
			assert.Zero(t, f.repo.All()[0].FailCount)
		})
	}
}

// TestCheckCodeLatest 检查同一个号发了两条时只认新的那条，错的次数也记在新的那条上。
func TestCheckCodeLatest(t *testing.T) {
	f := newFixture()
	oldCode := f.send(t)
	f.clock.Advance(biz.SendInterval)
	newCode := f.send(t)
	if oldCode == newCode {
		t.Skip("the two random codes happen to be equal")
	}
	_, err := f.check(t, oldCode)
	require.ErrorIs(t, err, biz.ErrInvalidCode)
	id, err := f.check(t, newCode)
	require.NoError(t, err)
	assert.EqualValues(t, 2, id)
	assert.Zero(t, f.repo.All()[0].FailCount, "the old one is not touched")
	assert.Equal(t, 1, f.repo.All()[1].FailCount)
}

// TestCheckCodeConcurrently 检查同时 20 次填错，都不过，错的次数正好是 5。
func TestCheckCodeConcurrently(t *testing.T) {
	f := newFixture()
	wrong := wrongCode(f.send(t))
	errs := make([]error, 20)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, errs[i] = f.uc.CheckCode(t.Context(), mobile, biz.PurposeRegister, wrong) })
	}
	wg.Wait()
	for _, err := range errs {
		require.ErrorIs(t, err, biz.ErrInvalidCode)
	}
	assert.Equal(t, biz.MaxFails, f.repo.All()[0].FailCount)
}

// TestCheckCodeStorageErrors 检查读库、占一次、还回去出错时原样返回，不当成验证码不对。
func TestCheckCodeStorageErrors(t *testing.T) {
	for _, op := range []string{"find", "take", "return"} {
		t.Run(op, func(t *testing.T) {
			f := newFixture()
			code := f.send(t)
			f.repo.FailOn = op
			id, err := f.check(t, code)
			require.ErrorIs(t, err, biztest.ErrStorage)
			assert.Zero(t, id)
		})
	}
}

// sendCode 用内存仓储依次准备、保存、发送验证码。
func sendCode(uc *biz.CodeUsecase, ctx context.Context, p biz.SendCodeParams) error {
	code, err := uc.PrepareCode(ctx, p)
	if err != nil {
		return err
	}
	if err := uc.SaveCode(ctx, code); err != nil {
		return err
	}
	return uc.SendCode(ctx, code)
}
