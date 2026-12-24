package iauth_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/iauth"
)

// 测试用的两把密钥，都是 32 个字节。
var (
	testKey  = []byte("0123456789abcdef0123456789abcdef")
	otherKey = []byte("fedcba9876543210fedcba9876543210")
)

// testNow 是测试里的“现在”：整秒、UTC，故意取一个早就过去的时间。
// 在这个时间签的 token 按系统的时间早过期了，还能验过，就说明过没过期是按传进来的 now 判的。
var testNow = time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)

// newSigner 用密钥 key 建一个有效期 1 小时的 TokenSigner。
func newSigner(t *testing.T, key []byte) *iauth.TokenSigner {
	t.Helper()
	s, err := iauth.NewTokenSigner(key, time.Hour)
	require.NoError(t, err)
	return s
}

// sampleClaims 返回一份填好的 Claims，签发和过期时间没填。
func sampleClaims() iauth.Claims {
	return iauth.Claims{
		AccountID:         1001,
		LoginName:         "13800000000",
		AccountType:       1,
		AccountCode:       "00000001",
		TenantID:          7,
		TenantCode:        "GS000001",
		CredentialVersion: 3,
		ChainID:           "01JFK3Z8Q4V9T2M6X0R5W7Y1AB",
	}
}

// rawClaims 返回 sampleClaims 那份内容在 JWT 里的样子，十项齐全，在 testNow 签发、1 小时后过期。
// 测试拿它绕开 Sign 直接造 token：换算法、去掉某一项、把某一项写错。
func rawClaims() jwt.MapClaims {
	return jwt.MapClaims{
		"sub":                "1001",
		"login_name":         "13800000000",
		"account_type":       1,
		"account_code":       "00000001",
		"tenant_id":          7,
		"tenant_code":        "GS000001",
		"credential_version": 3,
		"chain_id":           "01JFK3Z8Q4V9T2M6X0R5W7Y1AB",
		"iat":                testNow.Unix(),
		"exp":                testNow.Add(time.Hour).Unix(),
	}
}

// signRaw 用指定的算法和密钥给 claims 签名，返回 token。
func signRaw(t *testing.T, method jwt.SigningMethod, key any, claims jwt.MapClaims) string {
	t.Helper()
	token, err := jwt.NewWithClaims(method, claims).SignedString(key)
	require.NoError(t, err)
	return token
}

// decodeSegment 把 token 的第 i 段（0 是头部，1 是内容）解出来。
func decodeSegment(t *testing.T, token string, i int) map[string]any {
	t.Helper()
	parts := strings.Split(token, ".")
	require.Len(t, parts, 3)
	raw, err := base64.RawURLEncoding.DecodeString(parts[i])
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	return m
}

// TestNewTokenSigner 检查密钥不到 32 个字节、有效期不大于 0 都建不出 TokenSigner。
func TestNewTokenSigner(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  []byte
		ttl  time.Duration
	}{
		{"31-byte key", make([]byte, 31), time.Hour},
		{"nil key", nil, time.Hour},
		{"zero ttl", testKey, 0},
		{"negative ttl", testKey, -time.Second},
	} {
		s, err := iauth.NewTokenSigner(tc.key, tc.ttl)
		assert.Error(t, err, tc.name)
		assert.Nil(t, s, tc.name)
	}

	s, err := iauth.NewTokenSigner(make([]byte, 32), time.Second)
	require.NoError(t, err)
	assert.NotNil(t, s)
}

// TestNewTokenSignerCopiesKey 检查建好以后调用方再改它手里的密钥，不影响 TokenSigner。
func TestNewTokenSignerCopiesKey(t *testing.T) {
	key := bytes.Clone(testKey)
	s := newSigner(t, key)
	key[0] ^= 0xff

	token, _ := s.Sign(sampleClaims(), testNow)
	_, err := newSigner(t, testKey).Verify(token, testNow)
	assert.NoError(t, err)
}

// TestSignVerify 检查签出来再验，每一项都和签的时候一样；签发和过期时间由 Sign 填，传进来的不看。
func TestSignVerify(t *testing.T) {
	s := newSigner(t, testKey)
	in := sampleClaims()
	in.IssuedAt = testNow.Add(-24 * time.Hour)
	in.ExpiresAt = testNow.Add(24 * time.Hour)

	token, expiresIn := s.Sign(in, testNow)
	assert.Equal(t, 3600, expiresIn)

	got, err := s.Verify(token, testNow)
	require.NoError(t, err)
	assert.True(t, got.IssuedAt.Equal(testNow), "issued at %s", got.IssuedAt)
	assert.True(t, got.ExpiresAt.Equal(testNow.Add(time.Hour)), "expires at %s", got.ExpiresAt)
	assert.Equal(t, time.UTC, got.IssuedAt.Location())
	assert.Equal(t, time.UTC, got.ExpiresAt.Location())

	// 时间上面比过了，这里抹掉，再比其余各项
	got.IssuedAt, got.ExpiresAt = time.Time{}, time.Time{}
	assert.Equal(t, sampleClaims(), got)
}

// TestSignVerifyZeroValues 检查值是 0 或空串的内容也照样签、照样验：验的时候只看带没带，不看值。
func TestSignVerifyZeroValues(t *testing.T) {
	s := newSigner(t, testKey)
	token, _ := s.Sign(iauth.Claims{}, testNow)

	got, err := s.Verify(token, testNow)
	require.NoError(t, err)
	got.IssuedAt, got.ExpiresAt = time.Time{}, time.Time{}
	assert.Equal(t, iauth.Claims{}, got)
}

// TestSignOddValues 检查很偏的内容也签得出来、验得过：Sign 不返回错，签不出来的话调用方只会拿到一个空的 token。
func TestSignOddValues(t *testing.T) {
	s := newSigner(t, testKey)
	token, expiresIn := s.Sign(iauth.Claims{
		AccountID:         math.MaxUint64,
		LoginName:         "\xff\x00\"<租户>", // 不是合法的 UTF-8，还带控制字符和引号
		AccountType:       math.MinInt8,
		TenantID:          math.MaxUint64,
		CredentialVersion: math.MaxUint32,
	}, testNow)
	assert.Equal(t, 3600, expiresIn)

	got, err := s.Verify(token, testNow)
	require.NoError(t, err)
	assert.Equal(t, uint64(math.MaxUint64), got.AccountID)
	assert.Equal(t, uint64(math.MaxUint64), got.TenantID)
}

// TestSignTruncatesToSeconds 检查 now 里不满一秒的部分被丢掉。
func TestSignTruncatesToSeconds(t *testing.T) {
	s := newSigner(t, testKey)
	token, _ := s.Sign(sampleClaims(), testNow.Add(700*time.Millisecond))

	got, err := s.Verify(token, testNow)
	require.NoError(t, err)
	assert.True(t, got.IssuedAt.Equal(testNow), "issued at %s", got.IssuedAt)
	assert.True(t, got.ExpiresAt.Equal(testNow.Add(time.Hour)), "expires at %s", got.ExpiresAt)
}

// TestSignPayload 检查 JWT 里的名字和写法：头部是 HS256，内容正好是那十项，sub 是字符串，租户 id 是数字，时间是秒。
func TestSignPayload(t *testing.T) {
	token, _ := newSigner(t, testKey).Sign(sampleClaims(), testNow)

	assert.Equal(t, map[string]any{"alg": "HS256", "typ": "JWT"}, decodeSegment(t, token, 0))
	// JSON 里的数字解出来都是 float64
	assert.Equal(t, map[string]any{
		"sub":                "1001",
		"login_name":         "13800000000",
		"account_type":       float64(1),
		"account_code":       "00000001",
		"tenant_id":          float64(7),
		"tenant_code":        "GS000001",
		"credential_version": float64(3),
		"chain_id":           "01JFK3Z8Q4V9T2M6X0R5W7Y1AB",
		"iat":                float64(testNow.Unix()),
		"exp":                float64(testNow.Add(time.Hour).Unix()),
	}, decodeSegment(t, token, 1))
}

// TestVerifyRawClaims 检查 rawClaims 造出来的 token 用 HS256 和对的密钥签了就能验过，内容和 sampleClaims 一样。
// 下面几个测试都在它上面改一处再看验不验得过，先保证不改的时候是好的。
func TestVerifyRawClaims(t *testing.T) {
	got, err := newSigner(t, testKey).Verify(signRaw(t, jwt.SigningMethodHS256, testKey, rawClaims()), testNow)
	require.NoError(t, err)
	got.IssuedAt, got.ExpiresAt = time.Time{}, time.Time{}
	assert.Equal(t, sampleClaims(), got)
}

// TestVerifyExpiry 检查过期前一秒能验过，到了过期时间验不过；过没过期按传进来的 now 判，不按系统的时间。
func TestVerifyExpiry(t *testing.T) {
	s := newSigner(t, testKey)

	// 在过去签的：按系统的时间早过期了，按 now 还没有
	token, _ := s.Sign(sampleClaims(), testNow)
	exp := testNow.Add(time.Hour)
	_, err := s.Verify(token, exp.Add(-time.Second))
	assert.NoError(t, err)
	for _, now := range []time.Time{exp, exp.Add(time.Second), exp.Add(24 * time.Hour)} {
		_, err = s.Verify(token, now)
		assert.ErrorIs(t, err, iauth.ErrTokenExpired, "now %s", now)
		assert.NotErrorIs(t, err, iauth.ErrTokenInvalid, "now %s", now)
	}

	// 在将来签的：按系统的时间还没过期，按 now 已经到了
	future := time.Date(2999, 1, 2, 3, 4, 5, 0, time.UTC)
	token, _ = s.Sign(sampleClaims(), future)
	_, err = s.Verify(token, future.Add(time.Hour-time.Second))
	assert.NoError(t, err)
	_, err = s.Verify(token, future.Add(time.Hour))
	assert.ErrorIs(t, err, iauth.ErrTokenExpired)
}

// TestVerifyWrongKey 检查换一把密钥验不过。
func TestVerifyWrongKey(t *testing.T) {
	token, _ := newSigner(t, testKey).Sign(sampleClaims(), testNow)

	_, err := newSigner(t, otherKey).Verify(token, testNow)
	assert.ErrorIs(t, err, iauth.ErrTokenInvalid)
	assert.NotErrorIs(t, err, iauth.ErrTokenExpired)

	// 密钥不对，过没过期都是不能认，不说过期
	_, err = newSigner(t, otherKey).Verify(token, testNow.Add(2*time.Hour))
	assert.ErrorIs(t, err, iauth.ErrTokenInvalid)
	assert.NotErrorIs(t, err, iauth.ErrTokenExpired)
}

// TestVerifyTampered 检查改掉内容里一个字节、改掉签名里一个字符都验不过。
func TestVerifyTampered(t *testing.T) {
	s := newSigner(t, testKey)
	token, _ := s.Sign(sampleClaims(), testNow)
	parts := strings.Split(token, ".")
	require.Len(t, parts, 3)

	// 内容：把租户编号 GS000001 的最后一个字改成 2，别的不动，签名还是原来的
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	changed := bytes.Replace(payload, []byte("GS000001"), []byte("GS000002"), 1)
	require.NotEqual(t, payload, changed)
	_, err = s.Verify(parts[0]+"."+base64.RawURLEncoding.EncodeToString(changed)+"."+parts[2], testNow)
	assert.ErrorIs(t, err, iauth.ErrTokenInvalid)

	// 签名：改第一个字符。不改最后一个，它只有前 4 位算数，改了解出来可能还是原来的字节
	first := "A"
	if strings.HasPrefix(parts[2], "A") {
		first = "B"
	}
	_, err = s.Verify(parts[0]+"."+parts[1]+"."+first+parts[2][1:], testNow)
	assert.ErrorIs(t, err, iauth.ErrTokenInvalid)
}

// TestVerifyAlgNone 检查头部写 alg: none 的验不过：不带签名的、带着原来签名的都不行。
func TestVerifyAlgNone(t *testing.T) {
	s := newSigner(t, testKey)

	// jwt 库正经造出来的 none：签名那一段是空的
	token := signRaw(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, rawClaims())
	assert.Equal(t, "none", decodeSegment(t, token, 0)["alg"])
	_, err := s.Verify(token, testNow)
	assert.ErrorIs(t, err, iauth.ErrTokenInvalid)

	// 拿一个好的 token，只把头部换掉
	good := strings.Split(signRaw(t, jwt.SigningMethodHS256, testKey, rawClaims()), ".")
	require.Len(t, good, 3)
	for _, header := range []string{
		`{"alg":"none","typ":"JWT"}`,
		`{"alg":"None","typ":"JWT"}`,
		`{"alg":"NONE","typ":"JWT"}`,
		`{"alg":"","typ":"JWT"}`,
		`{"typ":"JWT"}`,
	} {
		h := base64.RawURLEncoding.EncodeToString([]byte(header))
		for _, sig := range []string{"", good[2]} {
			_, err = s.Verify(h+"."+good[1]+"."+sig, testNow)
			assert.ErrorIs(t, err, iauth.ErrTokenInvalid, "header %s, signature %q", header, sig)
		}
	}
}

// TestVerifyOtherAlg 检查用同一把密钥、别的算法（HS384、HS512）签的验不过。
func TestVerifyOtherAlg(t *testing.T) {
	s := newSigner(t, testKey)
	for _, method := range []jwt.SigningMethod{jwt.SigningMethodHS384, jwt.SigningMethodHS512} {
		_, err := s.Verify(signRaw(t, method, testKey, rawClaims()), testNow)
		assert.ErrorIs(t, err, iauth.ErrTokenInvalid, method.Alg())
	}
}

// TestVerifyGarbage 检查乱写的字符串验不过。
func TestVerifyGarbage(t *testing.T) {
	s := newSigner(t, testKey)
	for _, token := range []string{
		"",
		" ",
		"abc",
		"not a token at all",
		"a.b",
		"a.b.c",
		"a.b.c.d",
		"..",
		"eyJhbGciOiJIUzI1NiJ9.e30.",         // 头部 {"alg":"HS256"}，内容 {}，没有签名
		"eyJhbGciOiJIUzI1NiJ9.bm90IGpzb24.", // 内容不是 JSON
	} {
		_, err := s.Verify(token, testNow)
		assert.ErrorIs(t, err, iauth.ErrTokenInvalid, "token %q", token)
	}
}

// TestVerifyMissingClaim 检查十项里少了任何一项都验不过；又少一项、又过期的，也算不能认，不算过期。
func TestVerifyMissingClaim(t *testing.T) {
	s := newSigner(t, testKey)
	for name := range rawClaims() {
		claims := rawClaims()
		delete(claims, name)
		token := signRaw(t, jwt.SigningMethodHS256, testKey, claims)

		_, err := s.Verify(token, testNow)
		assert.ErrorIs(t, err, iauth.ErrTokenInvalid, "without %s", name)

		_, err = s.Verify(token, testNow.Add(2*time.Hour))
		assert.ErrorIs(t, err, iauth.ErrTokenInvalid, "without %s, expired", name)
		assert.NotErrorIs(t, err, iauth.ErrTokenExpired, "without %s, expired", name)
	}
}

// TestVerifyBadClaim 检查十项都在、但某一项写得不对的验不过。
func TestVerifyBadClaim(t *testing.T) {
	s := newSigner(t, testKey)
	for _, tc := range []struct {
		desc  string
		name  string
		value any
	}{
		{"sub is not a number", "sub", "zhang"},
		{"sub is negative", "sub", "-1"},
		{"sub is empty", "sub", ""},
		{"sub is a JSON number", "sub", 1001},
		{"login name is a number", "login_name", int64(13800000000)},
		{"login name is null", "login_name", nil},
		{"account type is a string", "account_type", "1"},
		{"account type is out of range", "account_type", 300},
		{"tenant id is a string", "tenant_id", "7"},
		{"tenant id is negative", "tenant_id", -7},
		{"credential version is negative", "credential_version", -1},
		{"credential version is a fraction", "credential_version", 1.5},
		{"chain id is a number", "chain_id", 1},
		{"exp is not a time", "exp", "tomorrow"},
		{"iat is not a time", "iat", "today"},
	} {
		claims := rawClaims()
		claims[tc.name] = tc.value
		_, err := s.Verify(signRaw(t, jwt.SigningMethodHS256, testKey, claims), testNow)
		assert.ErrorIs(t, err, iauth.ErrTokenInvalid, tc.desc)
	}
}
