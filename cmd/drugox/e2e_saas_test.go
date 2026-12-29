//go:build e2e

package main

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 它依赖的 go-sqlite3 注册了 database/sql 的驱动 sqlite3，openDB 用
)

// goods 是一个商品。
type goods struct {
	ID     uint64 `json:"goods_id"`
	Name   string `json:"name"`
	Price  int64  `json:"price"`
	Status int    `json:"status"`
}

// businessDatabase 是一个登记过的业务库。
type businessDatabase struct {
	Name            string `json:"name"`
	Configured      bool   `json:"configured"`
	AcceptNewTenant bool   `json:"accept_new_tenant"`
	TenantCount     int64  `json:"tenant_count"`
}

// tokenPair 是登录、续期拿到的一对 token。
type tokenPair struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	RefreshToken string `json:"refresh_token"`
}

// shop 是一个商家。
type shop struct {
	name     string
	mobile   string // 注册的手机号，也是第一个账号的登录名
	password string
	code     string    // 租户编号，注册后才有
	token    tokenPair // 登录后才有
	goods    goods     // 自己的那一个商品，建好后才有
}

// auth 返回带着商家的 access token 的请求头，header 是成对的其他请求头。
func (sh *shop) auth(header ...string) []string {
	return append([]string{"Authorization", "Bearer " + sh.token.AccessToken}, header...)
}

// goodsURL 返回商家自己的那个商品的地址。
func (sh *shop) goodsURL(url string) string { return url + "/goods/" + itoa(sh.goods.ID) }

// TestE2ESaaS 验证三个商家互相看不到：A、B 在业务库 shop_biz_01，C 在 shop_biz_03，从注册、登录开始管自己的商品；
// 再验证开通应用、员工和角色、续期和退出、租户停用和到期、同一个手机号不能注册两次。
func TestE2ESaaS(t *testing.T) {
	t.Parallel()
	p := newProject(t, "--profile", "saas")
	p.moduleNew("product")
	p.publicProducts()
	p.check()
	p.write(".env", p.read(".env.example")) // 签名密钥是必填的环境变量
	p.init()
	p.build()
	decode[product](t, p.app("product", "create", "--name", "Desk"))

	s := p.serve()
	// 样板模块能和别的模块共存：它不分租户，商品接口的鉴权也管不到它
	assert.Equal(t, "Desk", decode[product](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/products/1", nil)).Name)

	a := &shop{name: "Shop A", mobile: "13800000001", password: "password-of-a"}
	b := &shop{name: "Shop B", mobile: "13800000002", password: "password-of-b"}
	c := &shop{name: "Shop C", mobile: "13800000003", password: "password-of-c"}
	shops := []*shop{a, b, c}

	// 没有登记业务库时注册不了；整个事务回滚，验证码没有用掉，登记以后接着用
	code := sendCode(t, s, a.mobile)
	body := register(t, http.StatusServiceUnavailable, s.url, a, code)
	assert.Equal(t, "NO_DATABASE_AVAILABLE", errorCode(t, body))

	// 注册时从收新租户的库里随机挑，每次只开一个，就知道分到哪个
	p.app("tenants", "database", "add", "shop_biz_01", "--accept-new-tenant")
	a.registered(t, s.url, code)
	b.registered(t, s.url, sendCode(t, s, b.mobile))
	p.app("tenants", "database", "close", "shop_biz_01")
	// 服务启动后登记一个配置里没有的新库，独立的迁移进程按登记表找到它。
	p.app("tenants", "database", "add", "shop_biz_03")
	p.app("migrate", "up", "--group", "business", "--conn", "shop_biz_03")
	p.app("tenants", "database", "open", "shop_biz_03")
	c.registered(t, s.url, sendCode(t, s, c.mobile))
	assert.Equal(t, []string{"GS000001", "GS000002", "GS000003"}, []string{a.code, b.code, c.code})
	databases := []businessDatabase{
		{Name: "shop_biz_01", Configured: true, AcceptNewTenant: false, TenantCount: 2},
		{Name: "shop_biz_03", Configured: true, AcceptNewTenant: true, TenantCount: 1},
	}
	assert.Equal(t, databases, decode[list[businessDatabase]](t, p.app("tenants", "database", "list")).Items)

	for _, sh := range shops {
		sh.token = login(t, s.url, sh)
	}
	a.goods = createGoods(t, s.url, a, "Goods of A")
	b.goods = createGoods(t, s.url, b, "Goods of B")

	// 两个业务库各发各的商品 ID，会重复：同一个 ID，A 和 C 各看各的
	same := createGoods(t, s.url, c, "Temporary goods of C")
	require.Equal(t, a.goods.ID, same.ID, "the first goods of each business database")
	for sh, want := range map[*shop]goods{a: a.goods, c: same} {
		got := decode[goods](t, expect(t, http.StatusOK, http.MethodGet, s.url+"/goods/"+itoa(same.ID), nil, sh.auth()...))
		assert.Equal(t, want, got, sh.name)
	}
	// 下面拿别家的商品 ID 去试，三家的 ID 要各不相同，不然查到的是自己的：C 占掉 A、B 用过的两个再删掉，删掉的 ID 不会再发。
	// 删的时候 A、B 的库里也有这两个 ID，后面的 assertOwnGoods 检查没有删错
	next := createGoods(t, s.url, c, "Temporary goods of C")
	for _, g := range []goods{same, next} {
		expect(t, http.StatusNoContent, http.MethodDelete, s.url+"/goods/"+itoa(g.ID), nil, c.auth()...)
	}
	c.goods = createGoods(t, s.url, c, "Goods of C")
	require.Equal(t, []uint64{1, 2, 3}, []uint64{a.goods.ID, b.goods.ID, c.goods.ID})

	// 自己的能改；拿别家的商品 ID 查、改、删都是 404，做完以后每家的列表里还是只有自己的，内容没被改过
	for i, sh := range shops {
		in := map[string]any{"name": sh.goods.Name, "price": 100 * (i + 1), "status": 2}
		sh.goods = decode[goods](t, expect(t, http.StatusOK, http.MethodPut, sh.goodsURL(s.url), in, sh.auth()...))
		assert.Equal(t, int64(100*(i+1)), sh.goods.Price, sh.name)
	}
	for _, sh := range shops {
		assertOwnGoods(t, s.url, sh)
		for _, other := range shops {
			if other == sh {
				continue
			}
			target := other.goodsURL(s.url)
			expect(t, http.StatusNotFound, http.MethodGet, target, nil, sh.auth()...)
			expect(t, http.StatusNotFound, http.MethodPut, target, map[string]any{"name": "Taken by " + sh.name, "price": 1}, sh.auth()...)
			expect(t, http.StatusNotFound, http.MethodDelete, target, nil, sh.auth()...)
		}
	}
	for _, sh := range shops {
		assertOwnGoods(t, s.url, sh)
	}

	// 不经过应用，直接数两个业务库文件里的行
	appDB := p.openDB("runtime/app.db")
	assert.Equal(t, map[uint64]int{tenantID(t, appDB, a): 1, tenantID(t, appDB, b): 1}, countGoods(t, p.openDB("runtime/shop_biz_01.db")))
	assert.Equal(t, map[uint64]int{tenantID(t, appDB, c): 1}, countGoods(t, p.openDB("runtime/shop_biz_03.db")))

	// 没登录的进不来；租户只认 token 里的，请求头写别家的不算
	expect(t, http.StatusUnauthorized, http.MethodGet, s.url+"/goods", nil)
	expect(t, http.StatusUnauthorized, http.MethodGet, s.url+"/goods", nil, "Authorization", "Bearer not-a-token")
	tenantC := []string{"x-tenant-id", itoa(tenantID(t, appDB, c))}
	expect(t, http.StatusUnauthorized, http.MethodGet, s.url+"/goods", nil, tenantC...)
	assertOwnGoods(t, s.url, a, tenantC...)
	expect(t, http.StatusNotFound, http.MethodGet, c.goodsURL(s.url), nil, a.auth(tenantC...)...)
	// 访问日志里的租户也是 token 里的 A，不是请求头写的 C
	accessLog := `msg="http request" .*\bpath=/goods/` + itoa(c.goods.ID) + ` status=404 .*\bx-tenant-id=`
	waitFor(t, 10*time.Second, func() (bool, string) {
		out := s.output()
		return regexp.MustCompile(accessLog + itoa(tenantID(t, appDB, a)) + `\b`).MatchString(out), "no access log with the tenant:\n" + out
	})
	assert.NotRegexp(t, accessLog+itoa(tenantID(t, appDB, c))+`\b`, s.output())

	checkApps(t, p, s.url, a, b)
	checkEmployees(t, s.url, a, b)

	// 续期：新的一对都能用。旧的 refresh token 刚用掉就再用一次，也换得到；过了宽限期再用当成被偷了，这次登录换出来的都不能再续。
	// 把用掉的时间改早，不用真的等
	first := login(t, s.url, b)
	second := refresh(t, s.url, first)
	retried := refresh(t, s.url, first)
	renewed := *b
	renewed.token = second
	assertOwnGoods(t, s.url, &renewed)
	third := refresh(t, s.url, second)
	updateOne(t, appDB, "UPDATE tenant_refresh_token SET used_at = ? WHERE token_hash = ?", time.Now().UTC().Add(-time.Minute), fmt.Sprintf("%x", sha256.Sum256([]byte(first.RefreshToken))))
	assertRefreshFails(t, s.url, first)
	assertRefreshFails(t, s.url, third)
	assertRefreshFails(t, s.url, retried)
	// 只作废那一次登录，B 最开始的登录还能续
	b.token = refresh(t, s.url, b.token)
	assertOwnGoods(t, s.url, b)

	// 退出后不能再续期
	last := login(t, s.url, b)
	expectForm(t, http.StatusOK, s.url+"/oauth/revoke", "token", last.RefreshToken)
	assertRefreshFails(t, s.url, last)

	// 停用 A、让 B 到期：手里的 access token 没过期，下一次请求就进不来，别家不受影响
	updateOne(t, appDB, "UPDATE tenant SET status = 2 WHERE tenant_code = ?", a.code)
	body = expect(t, http.StatusForbidden, http.MethodGet, s.url+"/goods", nil, a.auth()...)
	assert.Equal(t, "TENANT_DISABLED", errorCode(t, body))
	assertOwnGoods(t, s.url, b)
	updateOne(t, appDB, "UPDATE tenant SET expires_at = ? WHERE tenant_code = ?", time.Now().UTC().Add(-time.Minute), b.code)
	body = expect(t, http.StatusForbidden, http.MethodGet, s.url+"/goods", nil, b.auth()...)
	assert.Equal(t, "TENANT_EXPIRED", errorCode(t, body))
	assertOwnGoods(t, s.url, c)

	// 一个手机号只能注册一家。同一个号 60 秒只能发一次验证码，把上一条的发出时间改早，不用真的等
	updateOne(t, appDB, "UPDATE verification_contact SET sent_at = ? WHERE contact = ?", time.Now().UTC().Add(-2*time.Minute), c.mobile)
	body = register(t, http.StatusConflict, s.url, c, sendCode(t, s, c.mobile))
	assert.Equal(t, "CONFLICT", errorCode(t, body))
	assert.Equal(t, databases, decode[list[businessDatabase]](t, p.app("tenants", "database", "list")).Items, "no tenant is created")
}

// installedApp 是开通了的一个应用。
type installedApp struct {
	Code              string `json:"code"`
	Available         bool   `json:"available"`
	UnavailableReason string `json:"unavailable_reason"`
}

// checkApps 照项目 README 的“开通应用”走一遍：平台用命令建应用、上架；商家 a 安装免费应用、停用启用，
// 收费的由平台开通；商家 b 看不到 a 开通的。
func checkApps(t *testing.T, p *project, url string, a, b *shop) {
	t.Helper()
	for _, args := range [][]string{
		{"create", "shop", "--name", "Shop"},
		{"create", "coupon", "--name", "Coupons"},
		{"create", "report", "--name", "Reports", "--paid"},
		{"dependency", "add", "coupon", "shop"},
		{"publish", "shop"},
		{"publish", "coupon"},
		{"publish", "report"},
	} {
		p.app(append([]string{"apps"}, args...)...)
	}
	post := func(status int, path string, body any) string {
		t.Helper()
		return expect(t, status, http.MethodPost, url+path, body, a.auth()...)
	}
	installed := func(sh *shop) []installedApp {
		t.Helper()
		return decode[list[installedApp]](t, expect(t, http.StatusOK, http.MethodGet, url+"/tenant/installed-apps", nil, sh.auth()...)).Items
	}

	assert.Equal(t, "APP_DEPENDENCY_MISSING", errorCode(t, post(http.StatusConflict, "/tenant/app-store/coupon/install", nil)))
	post(http.StatusCreated, "/tenant/app-store/shop/install", nil)
	post(http.StatusCreated, "/tenant/app-store/coupon/install", nil)
	assert.Equal(t, "APP_HAS_DEPENDENTS", errorCode(t, post(http.StatusConflict, "/tenant/installed-apps/shop/disable", nil)))
	post(http.StatusOK, "/tenant/installed-apps/shop/disable", map[string]any{"confirmed": true})
	assert.Equal(t, []installedApp{
		{Code: "shop", UnavailableReason: "disabled_by_tenant"},
		{Code: "coupon", UnavailableReason: "dependency_unavailable"},
	}, installed(a))
	post(http.StatusOK, "/tenant/installed-apps/shop/enable", nil)

	assert.Equal(t, "APP_PAID", errorCode(t, post(http.StatusConflict, "/tenant/app-store/report/install", nil)))
	p.app("apps", "grant", a.code, "report", "--expires-at", "2030-01-01T00:00:00Z")
	assert.Equal(t, []installedApp{
		{Code: "shop", Available: true}, {Code: "coupon", Available: true}, {Code: "report", Available: true},
	}, installed(a))
	assert.Empty(t, installed(b), "each shop sees only its own apps")
}

// employee 是一个员工。
type employee struct {
	ID        uint64         `json:"employee_id"`
	LoginName string         `json:"login_name"`
	Status    int            `json:"status"`
	Name      string         `json:"name"`
	Roles     []employeeRole `json:"roles"`
}

// employeeRole 是员工分到的一个角色，也用来解码角色接口返回的角色。
type employeeRole struct {
	ID   uint64 `json:"role_id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

// checkEmployees 照项目 README 的“员工和角色”走一遍：注册人 a 是管理员，建角色、建员工、分角色；员工登录后能管商品，
// 调不了只给管理员的接口；停用后进不来，启用后要重新登录，删除后登录失败。商家 b 看不到 a 的员工和角色。
// 要在 checkApps 之后跑：应用是它建的。
func checkEmployees(t *testing.T, url string, a, b *shop) {
	t.Helper()
	// send 以 sh 的身份发请求，要求状态码是 status
	send := func(status int, sh *shop, method, path string, body any) string {
		t.Helper()
		return expect(t, status, method, url+path, body, sh.auth()...)
	}
	employees := func(sh *shop) []employee {
		t.Helper()
		return decode[list[employee]](t, send(http.StatusOK, sh, http.MethodGet, "/tenant/employees", nil)).Items
	}

	// 注册人自动是管理员，有一份员工资料
	registrants := employees(a)
	require.Len(t, registrants, 1)
	assert.Equal(t, a.mobile, registrants[0].LoginName)
	require.Len(t, registrants[0].Roles, 1)
	assert.Equal(t, "admin", registrants[0].Roles[0].Code)

	clerk := decode[employeeRole](t, send(http.StatusCreated, a, http.MethodPost, "/tenant/roles",
		map[string]any{"code": "clerk", "name": "Clerk"}))
	require.NotZero(t, clerk.ID)

	staff := &shop{name: "staff of " + a.name, mobile: "wang", password: "password-of-wang", code: a.code, goods: a.goods}
	created := decode[employee](t, send(http.StatusCreated, a, http.MethodPost, "/tenant/employees",
		map[string]any{"login_name": staff.mobile, "password": staff.password, "name": "Wang"}))
	require.NotZero(t, created.ID)
	assert.Equal(t, employee{ID: created.ID, LoginName: "wang", Status: 1, Name: "Wang", Roles: []employeeRole{}}, created)
	path := "/tenant/employees/" + itoa(created.ID)
	assigned := decode[employee](t, send(http.StatusOK, a, http.MethodPut, path+"/roles", map[string]any{"role_ids": []uint64{clerk.ID}}))
	assert.Equal(t, []employeeRole{clerk}, assigned.Roles)

	// 员工能管自己这家的商品，只给管理员的接口进不去；自定义角色不控制任何接口
	staff.token = login(t, url, staff)
	temp := createGoods(t, url, staff, "Goods by staff")
	expect(t, http.StatusNoContent, http.MethodDelete, url+"/goods/"+itoa(temp.ID), nil, staff.auth()...)
	assertOwnGoods(t, url, staff)
	for _, req := range []struct{ method, path string }{
		{http.MethodGet, "/tenant/employees"},
		{http.MethodGet, "/tenant/roles"},
		{http.MethodPost, "/tenant/app-store/report/install"},
	} {
		body := send(http.StatusForbidden, staff, req.method, req.path, nil)
		assert.Equal(t, "ADMIN_REQUIRED", errorCode(t, body), "%s %s", req.method, req.path)
	}
	send(http.StatusOK, staff, http.MethodGet, "/tenant/installed-apps", nil)

	// 别家的员工和角色和不存在的一样
	assert.Len(t, employees(b), 1, "each shop sees only its own employees")
	rolePath := "/tenant/roles/" + itoa(clerk.ID)
	send(http.StatusNotFound, b, http.MethodGet, path, nil)
	send(http.StatusNotFound, b, http.MethodPost, path+"/disable", nil)
	send(http.StatusNotFound, b, http.MethodDelete, path, nil)
	send(http.StatusNotFound, b, http.MethodGet, rolePath, nil)
	send(http.StatusNotFound, b, http.MethodDelete, rolePath, nil)

	// 停用后手里的 access token 马上进不来，也登录不了
	disabled := decode[employee](t, send(http.StatusOK, a, http.MethodPost, path+"/disable", nil))
	assert.Equal(t, 2, disabled.Status)
	body := expect(t, http.StatusForbidden, http.MethodGet, url+"/goods", nil, staff.auth()...)
	assert.Equal(t, "ACCOUNT_DISABLED", errorCode(t, body))
	loginFails := func(code string) {
		t.Helper()
		body := expectForm(t, http.StatusBadRequest, url+"/oauth/token",
			"grant_type", "password", "tenant_code", staff.code, "username", staff.mobile, "password", staff.password)
		assert.Equal(t, code, errorCode(t, body))
	}
	loginFails("ACCOUNT_DISABLED")

	// 启用后停用前的登录不恢复：access token 不认，refresh token 作废了，要重新登录
	send(http.StatusOK, a, http.MethodPost, path+"/enable", nil)
	expect(t, http.StatusUnauthorized, http.MethodGet, url+"/goods", nil, staff.auth()...)
	assertRefreshFails(t, url, staff.token)
	staff.token = login(t, url, staff)

	// 删除员工连账号一起删
	send(http.StatusNoContent, a, http.MethodDelete, path, nil)
	send(http.StatusNotFound, a, http.MethodGet, path, nil)
	expect(t, http.StatusUnauthorized, http.MethodGet, url+"/goods", nil, staff.auth()...)
	loginFails("INVALID_CREDENTIALS")
}

// sendCode 给手机号 mobile 发注册用的验证码，从 serve 的日志里读出来。
func sendCode(t *testing.T, s *server, mobile string) string {
	t.Helper()
	line := regexp.MustCompile(`msg="verification code" .*\bcontact=` + regexp.QuoteMeta(mobile) + ` .*\bcode=(\d{6})\b`)
	sent := len(line.FindAllString(s.output(), -1))
	expect(t, http.StatusOK, http.MethodPost, s.url+"/public/sms/send-code", map[string]any{"mobile": mobile, "purpose": 1})
	var codes [][]string
	waitFor(t, 10*time.Second, func() (bool, string) {
		out := s.output()
		codes = line.FindAllStringSubmatch(out, -1)
		return len(codes) > sent, fmt.Sprintf("no new verification code for %s in the log:\n%s", mobile, out)
	})
	return codes[len(codes)-1][1]
}

// register 用验证码 code 给商家 sh 注册租户，要求状态码是 status，返回响应体。
func register(t *testing.T, status int, url string, sh *shop, code string) string {
	t.Helper()
	return expect(t, status, http.MethodPost, url+"/public/tenant/register",
		map[string]any{"mobile": sh.mobile, "code": code, "tenant_name": sh.name, "password": sh.password})
}

// registered 用验证码 code 注册租户，要求成功，记下租户编号。
func (sh *shop) registered(t *testing.T, url, code string) {
	t.Helper()
	sh.code = decode[struct {
		TenantCode string `json:"tenant_code"`
	}](t, register(t, http.StatusOK, url, sh, code)).TenantCode
	require.NotEmpty(t, sh.code, sh.name)
}

// expectForm 用 POST 发一个表单，fields 是成对的字段名和值，要求状态码是 status，返回响应体。
// call、expect 发的是 JSON，/oauth/ 下的接口只收表单。
func expectForm(t *testing.T, status int, target string, fields ...string) string {
	t.Helper()
	form := url.Values{}
	for i := 0; i+1 < len(fields); i += 2 {
		form.Set(fields[i], fields[i+1])
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, target, strings.NewReader(form.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept-Language", "en")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, status, resp.StatusCode, "POST %s: %s", target, data)
	return string(data)
}

// login 用商家 sh 的手机号和密码登录，返回新的一对 token。
func login(t *testing.T, url string, sh *shop) tokenPair {
	t.Helper()
	return issuedTokens(t, expectForm(t, http.StatusOK, url+"/oauth/token",
		"grant_type", "password", "tenant_code", sh.code, "username", sh.mobile, "password", sh.password))
}

// refresh 用 old 的 refresh token 续期，返回新的一对 token。
func refresh(t *testing.T, url string, old tokenPair) tokenPair {
	t.Helper()
	pair := issuedTokens(t, expectForm(t, http.StatusOK, url+"/oauth/token",
		"grant_type", "refresh_token", "refresh_token", old.RefreshToken))
	require.NotEqual(t, old.RefreshToken, pair.RefreshToken, "each refresh token is used once")
	return pair
}

// issuedTokens 解码登录、续期成功的响应体，要求两个 token 都有。
func issuedTokens(t *testing.T, body string) tokenPair {
	t.Helper()
	pair := decode[tokenPair](t, body)
	require.Equal(t, "Bearer", pair.TokenType)
	require.NotEmpty(t, pair.AccessToken)
	require.NotEmpty(t, pair.RefreshToken)
	return pair
}

// assertRefreshFails 检查 old 的 refresh token 不能再续期。
func assertRefreshFails(t *testing.T, url string, old tokenPair) {
	t.Helper()
	body := expectForm(t, http.StatusBadRequest, url+"/oauth/token", "grant_type", "refresh_token", "refresh_token", old.RefreshToken)
	assert.Equal(t, "REFRESH_TOKEN_INVALID", errorCode(t, body))
}

// createGoods 给商家 sh 建一个名字是 name 的商品。
func createGoods(t *testing.T, url string, sh *shop, name string) goods {
	t.Helper()
	g := decode[goods](t, expect(t, http.StatusCreated, http.MethodPost, url+"/goods", map[string]any{"name": name, "price": 1990}, sh.auth()...))
	require.NotZero(t, g.ID)
	assert.Equal(t, goods{ID: g.ID, Name: name, Price: 1990, Status: 1}, g)
	return g
}

// assertOwnGoods 检查商家 sh 的商品列表里只有自己的那一个，内容和 sh.goods 一样；header 是成对的其他请求头。
func assertOwnGoods(t *testing.T, url string, sh *shop, header ...string) {
	t.Helper()
	page := decode[list[goods]](t, expect(t, http.StatusOK, http.MethodGet, url+"/goods", nil, sh.auth(header...)...))
	assert.Equal(t, list[goods]{Items: []goods{sh.goods}, Total: 1}, page, sh.name)
}

// errorCode 返回失败的响应体里的业务错误码。
func errorCode(t *testing.T, body string) string {
	t.Helper()
	return decode[struct {
		Code string `json:"code"`
	}](t, body).Code
}

// openDB 打开项目里的 SQLite 库文件 name（/ 分隔），不经过应用直接读写，文件不存在时读写会失败。
// 应用还在跑，碰上它在写时最多等 5 秒。
func (p *project) openDB(name string) *sql.DB {
	p.t.Helper()
	dsn := "file:" + filepath.Join(p.dir, filepath.FromSlash(name)) + "?mode=rw&_busy_timeout=5000"
	db, err := sql.Open("sqlite3", dsn)
	require.NoError(p.t, err)
	p.t.Cleanup(func() { _ = db.Close() })
	return db
}

// updateOne 在 db 上执行一条 UPDATE，要求正好改到一行。
// 时间要当参数传 time.Time：驱动写成的格式和应用写的一样，应用才读得回来。
func updateOne(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	res, err := db.ExecContext(t.Context(), query, args...)
	require.NoError(t, err, query)
	n, err := res.RowsAffected()
	require.NoError(t, err, query)
	require.EqualValues(t, 1, n, query)
}

// tenantID 从公共库 db 里查商家 sh 的租户 ID。
func tenantID(t *testing.T, db *sql.DB, sh *shop) uint64 {
	t.Helper()
	var id uint64
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT tenant_id FROM tenant WHERE tenant_code = ?", sh.code).Scan(&id), sh.name)
	return id
}

// countGoods 数业务库 db 里各家的商品有几行，键是租户 ID。
func countGoods(t *testing.T, db *sql.DB) map[uint64]int {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), "SELECT tenant_id, COUNT(*) FROM goods GROUP BY tenant_id")
	require.NoError(t, err)
	defer rows.Close()
	counts := map[uint64]int{}
	for rows.Next() {
		var (
			id uint64
			n  int
		)
		require.NoError(t, rows.Scan(&id, &n))
		counts[id] = n
	}
	require.NoError(t, rows.Err())
	return counts
}
