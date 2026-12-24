package iauth

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Claims 是 access token 里带的内容。
type Claims struct {
	AccountID         uint64    // 账号 id
	LoginName         string    // 登录名
	AccountType       int8      // 账号的类型
	AccountCode       string    // 账号的编号
	TenantID          uint64    // 租户 id
	TenantCode        string    // 租户编号
	CredentialVersion uint32    // 凭证版本
	ChainID           string    // 链的编号，ULID 的 26 个字符
	IssuedAt          time.Time // 签发时由 Sign 填
	ExpiresAt         time.Time // 签发时由 Sign 填
}

// ErrTokenInvalid 表示 token 不能认：签名不对、格式不对、不是 HS256 签的，或者少了该有的内容。
// TokenSigner.Verify 返回的错用 errors.Is 认。
var ErrTokenInvalid = errors.New("iauth: token invalid")

// ErrTokenExpired 表示 token 本身是对的，只是过期了。
// TokenSigner.Verify 返回的错用 errors.Is 认。
var ErrTokenExpired = errors.New("iauth: token expired")

// minSigningKeyBytes 是签名密钥最少几个字节：HS256 用 SHA-256，密钥至少要和它的结果一样长（32 个字节）。
const minSigningKeyBytes = 32

// TokenSigner 签发和验 access token。token 是 JWT，用 HS256 签名，验的时候不查表。
// 建好以后不再改动，可以同时给多个请求用。
type TokenSigner struct {
	key       []byte        // 签名密钥
	accessTTL time.Duration // access token 的有效期
}

// NewTokenSigner 用签名密钥 key 和 access token 的有效期 accessTTL 建一个 TokenSigner。
// key 不到 32 个字节、accessTTL 不大于 0 时返回错。
// JWT 里的时间精确到秒，有效期里不满一秒的部分不算。
func NewTokenSigner(key []byte, accessTTL time.Duration) (*TokenSigner, error) {
	if len(key) < minSigningKeyBytes {
		return nil, fmt.Errorf("iauth: signing key must be at least %d bytes, got %d", minSigningKeyBytes, len(key))
	}
	if accessTTL <= 0 {
		return nil, fmt.Errorf("iauth: access token ttl must be positive, got %s", accessTTL)
	}
	// 抄一份：调用方以后改它手里的那份，不影响这里
	return &TokenSigner{key: bytes.Clone(key), accessTTL: accessTTL}, nil
}

// jwtClaims 是 Claims 写进 JWT 时的样子。sub、iat、exp 用 jwt 库现成的字段，库里验过期也是看它们。
// 其余几项用指针：验的时候靠它分清“没带这一项”和“带了，值是 0 或空串”。
type jwtClaims struct {
	jwt.RegisteredClaims
	LoginName         *string `json:"login_name"`
	AccountType       *int8   `json:"account_type"`
	AccountCode       *string `json:"account_code"`
	TenantID          *uint64 `json:"tenant_id"`
	TenantCode        *string `json:"tenant_code"`
	CredentialVersion *uint32 `json:"credential_version"`
	ChainID           *string `json:"chain_id"`
}

// claims 把 JWT 里的内容转回 Claims。少了哪一项，或者 sub 不是账号 id，返回错。
// 只看带没带，不看值：值是 0 或空串的也算带了。
func (jc *jwtClaims) claims() (Claims, error) {
	for _, item := range []struct {
		name    string
		missing bool
	}{
		{"sub", jc.Subject == ""},
		{"login_name", jc.LoginName == nil},
		{"account_type", jc.AccountType == nil},
		{"account_code", jc.AccountCode == nil},
		{"tenant_id", jc.TenantID == nil},
		{"tenant_code", jc.TenantCode == nil},
		{"credential_version", jc.CredentialVersion == nil},
		{"chain_id", jc.ChainID == nil},
		{"iat", jc.IssuedAt == nil},
		{"exp", jc.ExpiresAt == nil},
	} {
		if item.missing {
			return Claims{}, fmt.Errorf("claim %s is missing", item.name)
		}
	}
	accountID, err := strconv.ParseUint(jc.Subject, 10, 64)
	if err != nil {
		return Claims{}, fmt.Errorf("claim sub is not an account id: %w", err)
	}
	return Claims{
		AccountID:         accountID,
		LoginName:         *jc.LoginName,
		AccountType:       *jc.AccountType,
		AccountCode:       *jc.AccountCode,
		TenantID:          *jc.TenantID,
		TenantCode:        *jc.TenantCode,
		CredentialVersion: *jc.CredentialVersion,
		ChainID:           *jc.ChainID,
		IssuedAt:          jc.IssuedAt.UTC(),
		ExpiresAt:         jc.ExpiresAt.UTC(),
	}, nil
}

// Sign 签发一个 access token，返回 token 和有效期的秒数 expiresIn。
// 签发时间是 now，过期时间是 now 加有效期，都精确到秒，now 里不满一秒的部分丢掉；
// c 里传进来的 IssuedAt、ExpiresAt 不看。
func (s *TokenSigner) Sign(c Claims, now time.Time) (token string, expiresIn int) {
	expiresIn = int(s.accessTTL / time.Second)
	issuedAt := time.Unix(now.Unix(), 0)
	expiresAt := issuedAt.Add(time.Duration(expiresIn) * time.Second)

	// 不会出错，所以错不往外传：密钥一定是 []byte，SHA-256 一定在，内容只有数字、字符串和时间，都写得成 JSON
	token, _ = jwt.NewWithClaims(jwt.SigningMethodHS256, jwtClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.FormatUint(c.AccountID, 10),
			IssuedAt:  jwt.NewNumericDate(issuedAt),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
		LoginName:         &c.LoginName,
		AccountType:       &c.AccountType,
		AccountCode:       &c.AccountCode,
		TenantID:          &c.TenantID,
		TenantCode:        &c.TenantCode,
		CredentialVersion: &c.CredentialVersion,
		ChainID:           &c.ChainID,
	}).SignedString(s.key)
	return token, expiresIn
}

// Verify 验一个 access token，验过了返回里面的内容，时间是 UTC。
// 过没过期按传进来的 now 判，不按系统的时间：now 到了过期时间就算过期，返回 ErrTokenExpired。
// 只认 HS256 签的；别的算法、none、签名不对、格式不对、少了哪一项，都返回 ErrTokenInvalid。
// 又过期、又有别的毛病的，算 ErrTokenInvalid。返回的错用 errors.Is 认是哪一种。
func (s *TokenSigner) Verify(token string, now time.Time) (Claims, error) {
	var jc jwtClaims
	_, err := jwt.ParseWithClaims(token, &jc, s.keyFunc,
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(func() time.Time { return now }),
	)
	// jwt 库先验算法和签名，都过了才看过期。所以报过期的时候，jc 里的内容已经是验过签名的，
	// 接着往下看各项齐不齐；别的错一律当 token 不能认。
	expired := errors.Is(err, jwt.ErrTokenExpired)
	if err != nil && !expired {
		return Claims{}, fmt.Errorf("%w: %v", ErrTokenInvalid, err)
	}
	c, err := jc.claims()
	if err != nil {
		return Claims{}, fmt.Errorf("%w: %v", ErrTokenInvalid, err)
	}
	if expired {
		return Claims{}, fmt.Errorf("%w at %s", ErrTokenExpired, c.ExpiresAt.Format(time.RFC3339))
	}
	return c, nil
}

// keyFunc 把验签名用的密钥交给 jwt 库。只认 HS256 由 Verify 里的 jwt.WithValidMethods 管，这里不用再看算法。
func (s *TokenSigner) keyFunc(*jwt.Token) (any, error) {
	return s.key, nil
}
