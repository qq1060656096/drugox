package tenants

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/tenants/biz"
)

// TestNewUsecase 检查 NewUsecase 给出的业务规则查的是应用的公共库，没配数据库时返回错误。
func TestNewUsecase(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	uc, err := NewUsecase(&app.App{DB: dbs})
	require.NoError(t, err)

	tenant, err := uc.GetTenantByCode(t.Context(), " shop3 ")
	require.NoError(t, err)
	assert.EqualValues(t, 3, tenant.ID)
	tenant, err = uc.GetTenant(t.Context(), 1)
	require.NoError(t, err)
	assert.Equal(t, "SHOP1", tenant.Code)
	_, err = uc.GetTenant(t.Context(), 4)
	require.ErrorIs(t, err, biz.ErrNotFound)

	_, err = NewUsecase(&app.App{})
	require.ErrorIs(t, err, errNoDatabase)
}

// TestModule 检查模块的声明，以及 Boot 之后命令用的是应用的库；没配数据库时 Boot 返回错误。
func TestModule(t *testing.T) {
	m := Module()
	assert.Equal(t, "tenants", m.Name)
	assert.Equal(t, []string{"verification", "account"}, m.Requires)
	require.ErrorIs(t, m.Boot(t.Context(), &app.App{}), errNoDatabase)

	a := &app.App{DB: idbtest.Open(t)}
	require.NoError(t, m.Boot(t.Context(), a))
	cmds := m.Commands(t.Context(), a)
	require.Len(t, cmds, 1)
	assert.Equal(t, "tenants", cmds[0].Name())
	var out bytes.Buffer
	cmds[0].SetOut(&out)
	cmds[0].SetArgs([]string{"database", "add", "shop_biz_01"})
	require.NoError(t, cmds[0].ExecuteContext(t.Context()))
	assert.Contains(t, out.String(), `"name": "shop_biz_01"`)
}
