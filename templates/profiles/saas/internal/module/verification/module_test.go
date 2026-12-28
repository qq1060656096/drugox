package verification

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/service"
)

// loadConfig 把 content 写成配置文件再读成配置源。
func loadConfig(t *testing.T, content string) *mconfig.Source {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))
	src, err := mconfig.Load(file)
	require.NoError(t, err)
	return src
}

// TestNewUsecase 检查 NewUsecase 用应用的默认库存、把验证码打进应用的日志，境外区号的名单取自配置段 verification。
func TestNewUsecase(t *testing.T) {
	dbs, _ := idbtest.Open(t)
	logFile := filepath.Join(t.TempDir(), "app.log")
	logger, err := mlog.New(mlog.Config{Outputs: []mlog.OutputConfig{{Driver: "file", Format: "json", Options: map[string]any{"path": logFile}}}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, logger.Close()) })
	uc, err := NewUsecase(&app.App{DB: dbs, Log: logger, Config: loadConfig(t, "verification:\n  overseas_codes: [\"44\"]\n")})
	require.NoError(t, err)

	ctx := idb.Public.WithDB(t.Context(), dbs.MustDefault().DB())
	svc := service.NewCodeService(uc)
	require.NoError(t, svc.SendCode(ctx, &service.SendCodeInput{Mobile: "+44 7911 123456", Purpose: 1}))
	require.ErrorIs(t, svc.SendCode(ctx, &service.SendCodeInput{Mobile: "+44 7911 123456", Purpose: 1}), biz.ErrTooFrequent)
	var ve *mvalid.Error
	require.ErrorAs(t, svc.SendCode(ctx, &service.SendCodeInput{Mobile: "+852 1234 5678", Purpose: 1}), &ve)

	logged, err := os.ReadFile(logFile)
	require.NoError(t, err)
	assert.Contains(t, string(logged), `"msg":"verification code"`)
	assert.Contains(t, string(logged), `"contact":"+447911123456"`)
}

// TestBootErrors 检查没配数据库、配置段里有不认识的项时，NewUsecase 和模块的 Boot 都返回错误。
func TestBootErrors(t *testing.T) {
	for _, tt := range []struct {
		name string
		app  *app.App
		want string
	}{
		{"no database", &app.App{}, "database must be configured"},
		{"unknown item", &app.App{DB: new(mdb.Manager), Config: loadConfig(t, "verification:\n  no_such_item: 1\n")}, "no_such_item"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewUsecase(tt.app)
			require.ErrorContains(t, err, tt.want)
			require.ErrorContains(t, Module().Boot(t.Context(), tt.app), tt.want)
		})
	}
}
