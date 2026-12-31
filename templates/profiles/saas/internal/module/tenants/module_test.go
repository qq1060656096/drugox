package tenants

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mlog"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification"
	verificationbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
	verificationservice "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/service"
)

// TestNewUsecase 检查 NewUsecase 给出的业务规则查的是应用的公共库，没配数据库时返回错误。
func TestNewUsecase(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	uc, err := NewUsecase(&app.App{DB: dbs})
	require.NoError(t, err)

	ctx := idb.Public.WithDB(t.Context(), dbs.MustDefault().DB())
	tenant, err := uc.GetTenantByCode(ctx, " shop3 ")
	require.NoError(t, err)
	assert.EqualValues(t, 3, tenant.ID)
	tenant, err = uc.GetTenant(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, "SHOP1", tenant.Code)
	_, err = uc.GetTenant(ctx, 4)
	require.ErrorIs(t, err, biz.ErrNotFound)

	_, err = NewUsecase(&app.App{})
	require.ErrorIs(t, err, errNoDatabase)
}

// loadConfig 把 content 写成配置文件再读成配置源。
func loadConfig(t *testing.T, content string) *mconfig.Source {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))
	src, err := mconfig.Load(file)
	require.NoError(t, err)
	return src
}

// TestRegistrationLimitConfig 检查注册数据库并发数不能为负。
func TestRegistrationLimitConfig(t *testing.T) {
	_, err := readConfig(&app.App{Config: loadConfig(t, "tenants:\n  max_concurrent_registration_db: -1\n")})
	require.ErrorContains(t, err, "tenants.max_concurrent_registration_db")
}

// TestModule 检查模块的声明，以及 Boot 之后命令和注册接口用的都是应用的库；没填的时区用配置里的。
// 验证码从应用的日志里取，和开发时一样。
func TestModule(t *testing.T) {
	m := Module()
	assert.Equal(t, "tenants", m.Name)
	assert.Equal(t, []string{"verification", "account"}, m.Requires)

	logFile := filepath.Join(t.TempDir(), "app.log")
	logger, err := mlog.New(mlog.Config{Outputs: []mlog.OutputConfig{{Driver: "file", Format: "json", Options: map[string]any{"path": logFile}}}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, logger.Close()) })
	a := &app.App{DB: idbtest.Open(t), Log: logger, Config: loadConfig(t, "tenants:\n  default_time_zone: Asia/Tokyo\n  max_concurrent_registration_db: 1\n")}
	require.NoError(t, m.Boot(t.Context(), a))

	cmds := m.Commands(t.Context(), a)
	require.Len(t, cmds, 1)
	assert.Equal(t, "tenants", cmds[0].Name())
	var out bytes.Buffer
	cmds[0].SetOut(&out)
	cmds[0].SetArgs([]string{"database", "add", "shop_biz_01", "--accept-new-tenant"})
	require.NoError(t, cmds[0].ExecuteContext(idb.Public.WithDB(t.Context(), a.DB.MustDefault().DB())))
	assert.Contains(t, out.String(), `"name": "shop_biz_01"`)

	codes, err := verification.NewUsecase(a)
	require.NoError(t, err)
	require.NoError(t, verificationservice.NewCodeService(codes).SendCode(idb.Public.WithDB(t.Context(), a.DB.MustDefault().DB()), &verificationservice.SendCodeInput{Mobile: "13800000001", Purpose: int(verificationbiz.PurposeRegister)}))
	logged, err := os.ReadFile(logFile)
	require.NoError(t, err)
	code := regexp.MustCompile(`"code":"([0-9]{6})"`).FindSubmatch(logged)
	require.NotNil(t, code, string(logged))

	r := chi.NewRouter()
	r.Use(idbtest.Middleware(a.DB))
	m.Routes(r, a)
	body := fmt.Sprintf(`{"mobile": "13800000001", "code": "%s", "tenant_name": "Acme", "password": "passw0rd"}`, code[1])
	req := httptest.NewRequest(http.MethodPost, "/public/tenant/register", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	uc, err := NewUsecase(a)
	require.NoError(t, err)
	ctx := idb.Public.WithDB(t.Context(), a.DB.MustDefault().DB())
	tenant, err := uc.GetTenantByCode(ctx, "GS000001")
	require.NoError(t, err)
	assert.Equal(t, "Asia/Tokyo", tenant.TimeZone)
}

// TestBootErrors 检查没配数据库、配置段里有不认识的项、时区读不出来时 Boot 返回错误，应用启动不了。
func TestBootErrors(t *testing.T) {
	for _, tt := range []struct {
		name string
		app  *app.App
		want string
	}{
		{"no database", &app.App{}, errNoDatabase.Error()},
		{"unknown item", &app.App{DB: new(mdb.Manager), Config: loadConfig(t, "tenants:\n  no_such_item: 1\n")}, "no_such_item"},
		{"unknown time zone", &app.App{DB: new(mdb.Manager), Config: loadConfig(t, "tenants:\n  default_time_zone: Asia/Nowhere\n")}, "tenants.default_time_zone: "},
		{"time zone of the server", &app.App{DB: new(mdb.Manager), Config: loadConfig(t, "tenants:\n  default_time_zone: Local\n")}, "tenants.default_time_zone: "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorContains(t, Module().Boot(t.Context(), tt.app), tt.want)
		})
	}
}
