package entry

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/service"
)

// zhContext 返回带翻译器的 ctx，和 app 执行模块命令时一样：默认语言 zh-CN，
// 加载了 mvalid 和本模块的翻译（测试的当前目录是 entry/）。
func zhContext(t *testing.T) context.Context {
	t.Helper()
	tr, err := mlang.New(mlang.Config{SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(mvalid.TranslationsFS()))
	require.NoError(t, tr.Load(os.DirFS("../translations")))
	return mlang.WithTranslator(t.Context(), tr)
}

// runCommand 在 dbs 上组装 service，和模块的 Boot 一样；执行 tenants database 的子命令 args，返回标准输出和错误。
func runCommand(t *testing.T, dbs *mdb.Manager, args ...string) (string, error) {
	t.Helper()
	repo := data.NewDatabaseRepo()
	svc := service.NewDatabaseService(biz.NewDatabaseUsecase(repo, data.Configured(dbs, idb.BusinessConfig{Driver: "mysql", DSN: "app:secret@tcp(127.0.0.1:3306)/shop_biz_01?parseTime=true"})))
	cmd := Command(t.Context(), func() *service.DatabaseService {
		return svc
	})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(append([]string{"database"}, args...))
	err := cmd.ExecuteContext(idb.Public.WithDB(zhContext(t), dbs.MustDefault().DB()))
	return out.String(), err
}

// database 执行 add、open、close 这些打印一个业务库的子命令，返回打印的业务库。
func database(t *testing.T, dbs *mdb.Manager, args ...string) service.DatabaseOutput {
	t.Helper()
	out, err := runCommand(t, dbs, args...)
	require.NoError(t, err, args)
	var d service.DatabaseOutput
	require.NoError(t, json.Unmarshal([]byte(out), &d), out)
	return d
}

// list 执行 list 子命令，返回打印的全部业务库。
func list(t *testing.T, dbs *mdb.Manager) []service.DatabaseOutput {
	t.Helper()
	out, err := runCommand(t, dbs, "list")
	require.NoError(t, err)
	var l service.ListDatabaseOutput
	require.NoError(t, json.Unmarshal([]byte(out), &l), out)
	return l.Items
}

// TestDatabaseCommand 检查登记、列出、开始收、不再收新租户。Seed 放的三家租户，两家在 shop_biz_01，一家在 shop_biz_02。
func TestDatabaseCommand(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)

	out, err := runCommand(t, dbs, "list")
	require.NoError(t, err)
	assert.JSONEq(t, `{"items": []}`, out, "nothing is registered yet")

	out, err = runCommand(t, dbs, "add", "shop_biz_01")
	require.NoError(t, err)
	assert.JSONEq(t, `{"name": "shop_biz_01", "configured": true, "accept_new_tenant": false, "tenant_count": 2}`, out,
		"does not accept new tenants by default")
	assert.Equal(t, service.DatabaseOutput{Name: "shop_biz_02", Configured: true, AcceptNewTenant: true, TenantCount: 1},
		database(t, dbs, "add", "shop_biz_02", "--accept-new-tenant"))

	assert.True(t, database(t, dbs, "open", "shop_biz_01").AcceptNewTenant)
	assert.False(t, database(t, dbs, "close", "shop_biz_02").AcceptNewTenant)
	assert.Equal(t, []service.DatabaseOutput{
		{Name: "shop_biz_01", Configured: true, AcceptNewTenant: true, TenantCount: 2},
		{Name: "shop_biz_02", Configured: true, AcceptNewTenant: false, TenantCount: 1},
	}, list(t, dbs), "closing keeps the existing tenants")
}

// TestDatabaseCommandNotConfigured 检查登记过、后来从配置里拿掉的库：列表里标明不在配置里，还能关掉。
func TestDatabaseCommandNotConfigured(t *testing.T) {
	dbs := idbtest.Open(t)
	d, err := biz.NewDatabase(t.Context(), biz.AddDatabaseParams{Name: "shop_biz_99", AcceptNewTenant: true},
		time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	idbtest.Public(t, dbs, func(ctx context.Context) {
		_, err := data.NewDatabaseRepo().Save(ctx, d)
		require.NoError(t, err)
	})

	assert.Equal(t, []service.DatabaseOutput{{Name: "shop_biz_99", AcceptNewTenant: true}}, list(t, dbs))
	assert.Equal(t, service.DatabaseOutput{Name: "shop_biz_99"}, database(t, dbs, "close", "shop_biz_99"))
}

// TestDatabaseCommandErrors 检查翻译后的错误提示；出错的命令不改已经登记的。
func TestDatabaseCommandErrors(t *testing.T) {
	dbs := idbtest.Open(t)
	database(t, dbs, "add", "shop_biz_01")

	for _, tt := range []struct {
		name string
		args []string
		want string
	}{

		{"not configured", []string{"add", "shop_biz_99"}, "无法配置业务库 shop_biz_99，请检查 --host、--port 和 database.business.default"},
		{"already registered", []string{"add", "shop_biz_01", "--accept-new-tenant"}, "这个业务库已经登记过，要改收不收新租户用 open 或 close"},
		{"open not registered", []string{"open", "shop_biz_02"}, "这个业务库没有登记过，先用 add 登记"},
		{"close not registered", []string{"close", "shop_biz_02"}, "这个业务库没有登记过，先用 add 登记"},
		{"empty name", []string{"add", " "}, "name 不能为空"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := runCommand(t, dbs, tt.args...)
			require.EqualError(t, err, tt.want)
		})
	}
	for _, args := range [][]string{{"add"}, {"open"}, {"close"}, {"add", "shop_biz_01", "shop_biz_02"}, {"list", "shop_biz_01"}} {
		_, err := runCommand(t, dbs, args...)
		require.Error(t, err, args)
	}
	assert.Equal(t, []service.DatabaseOutput{{Name: "shop_biz_01", Configured: true}}, list(t, dbs))
}

// TestDatabaseAddress 验证只登记地址，列库和登记都不会打开连接池。
func TestDatabaseAddress(t *testing.T) {
	dbs := idbtest.Open(t)
	args := []string{"add", "shop_biz_03", "--host", " db.example.org ", "--port", "3307", "--accept-new-tenant"}
	want := service.DatabaseOutput{Name: "shop_biz_03", Host: "db.example.org", Port: 3307, Configured: true, AcceptNewTenant: true}
	assert.Equal(t, want, database(t, dbs, args...))
	assert.Equal(t, []service.DatabaseOutput{want}, list(t, dbs))
	_, err := dbs.Conn(idb.BusinessGroup, want.Name)
	assert.ErrorIs(t, err, mdb.ErrConnNotFound)
	for _, flags := range [][]string{{"--host", "db"}, {"--port", "3306"}, {"--host", "db", "--port", "0"}, {"--host", "db", "--port", "65536"}, {"--host", "db:3306", "--port", "3306"}} {
		_, err := runCommand(t, dbs, append([]string{"add", "bad"}, flags...)...)
		require.Error(t, err, flags)
	}
	assert.Len(t, list(t, dbs), 1)
}
