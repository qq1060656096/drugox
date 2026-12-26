package biz

import (
	"context"
	"errors"
	"strings"
	"time"
)

// 账号的类型，写在 Account.Type 里，对应表里的 account_type。建账号时定，之后不改。
const (
	// TypeInternal 是内部：租户自己的人，如老板和员工。
	TypeInternal int8 = 1
	// TypeExternal 是外部：租户以外的人，如买家。现在还没有建外部账号的代码。
	TypeExternal int8 = 2
)

// 账号的状态，写在 Account.Status 里，对应表里的 status。
const (
	// StatusEnabled 是启用。
	StatusEnabled int8 = 1
	// StatusDisabled 是停用。
	StatusDisabled int8 = 2
)

// 登录名是哪一种，写在 Account.LoginNameType 里，对应表里的 login_name_type。
const (
	// LoginNameCustom 是自己起的名字。
	LoginNameCustom int8 = 0
	// LoginNameMobile 是手机号。
	LoginNameMobile int8 = 1
	// LoginNameEmail 是邮箱。
	LoginNameEmail int8 = 2
)

// ErrNotFound 表示账号不存在：没有这个账号、已经删了，或者是别家租户的。AccountRepo 的实现找不到账号时返回它。
var ErrNotFound = errors.New("account: not found")

// Account 是一个账号：某家租户里的一个人。一个人在几家租户有账号，就是几个 Account。
type Account struct {
	// ID 是账号的 id。
	ID uint64
	// TenantID 是账号所在的租户的 id。
	TenantID uint64
	// Type 是类型：TypeInternal 或 TypeExternal。
	Type int8
	// LoginName 是登录名，都是小写，同一个租户、同一种类型、没删的账号里不重复。
	LoginName string
	// LoginNameType 是登录名是哪一种：LoginNameCustom、LoginNameMobile 或 LoginNameEmail。
	LoginNameType int8
	// Code 是编号，如 00000001，同一个租户、同一种类型里不重复，定了不改。
	Code string
	// PasswordHash 是密码的哈希，没有密码的账号是空串。
	PasswordHash string
	// Status 是状态：StatusEnabled 或 StatusDisabled。
	Status int8
	// CredentialVersion 是凭证版本：建账号时是 1，每改一次密码、每停用一次加一；和 token 里的不一样，token 就不认。
	CredentialVersion uint32
	// CreatedAt 是创建时间。
	CreatedAt time.Time
	// UpdatedAt 是最后修改时间。
	UpdatedAt time.Time
}

// NormalizeLoginName 把登录名整理成库里存的样子：转成小写。存之前和查之前都要整理，这样 Wang 和 wang
// 在每种数据库上都是同一个，不靠数据库的排序规则。它不去空白，手机号和邮箱由调用方先用 internal/infra/icontact 整理。
func NormalizeLoginName(loginName string) string { return strings.ToLower(loginName) }

// AccountRepo 是 AccountUsecase 需要的存取接口（接口定义在使用方），data 包实现它。
// 租户从 ctx 里取，认不出租户时返回包着 idb.ErrUnknownTenant 的错误；别家租户的、删了的账号都当成找不到。
type AccountRepo interface {
	// FindByLoginName 在类型是 accountType 的账号里按登录名找，loginName 是整理过的；找不到返回 ErrNotFound。
	FindByLoginName(ctx context.Context, accountType int8, loginName string) (*Account, error)
	// FindByID 按 id 找；找不到返回 ErrNotFound。
	FindByID(ctx context.Context, id uint64) (*Account, error)
	// ListByIDs 返回 id 在 ids 里的账号，按 id 从小到大排；没有的、删了的、别家租户的不在结果里。ids 不为空。
	ListByIDs(ctx context.Context, ids []uint64) ([]*Account, error)
}

// AccountUsecase 是找账号的规则。租户从 ctx 里取，调用前要先用 mtenant.WithID 放进去。
// 账号停没停用它不管，原样返回，由调用方看 Account.Status。
type AccountUsecase struct {
	repo AccountRepo
}

// NewAccountUsecase 创建 AccountUsecase。
func NewAccountUsecase(repo AccountRepo) *AccountUsecase {
	return &AccountUsecase{repo: repo}
}

// FindForLogin 按登录名找 ctx 里的租户的内部账号，登录时用；登录名不分大小写，找不到返回 ErrNotFound。
// 只在内部账号里找：外部账号用了同一个登录名也不会拿到它。
func (uc *AccountUsecase) FindForLogin(ctx context.Context, loginName string) (*Account, error) {
	return uc.repo.FindByLoginName(ctx, TypeInternal, NormalizeLoginName(loginName))
}

// GetAccount 按 id 找 ctx 里的租户的账号，鉴权时用；没有这个账号、已经删了，或者是别家租户的，都返回 ErrNotFound。
func (uc *AccountUsecase) GetAccount(ctx context.Context, id uint64) (*Account, error) {
	return uc.repo.FindByID(ctx, id)
}

// ListAccounts 按一批 id 找 ctx 里的租户的账号，按 id 从小到大排；没有的、已经删了的、别家租户的不在结果里，
// 不算错。ids 为空时返回空，不查库。
func (uc *AccountUsecase) ListAccounts(ctx context.Context, ids []uint64) ([]*Account, error) {
	if len(ids) == 0 {
		return []*Account{}, nil
	}
	return uc.repo.ListByIDs(ctx, ids)
}
