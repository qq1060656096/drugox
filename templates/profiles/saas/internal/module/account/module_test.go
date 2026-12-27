package account

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
)

// TestNewUsecase 检查 NewUsecase 用应用的公共库组装出来的 AccountUsecase 能查库：空库里找账号返回 ErrNotFound。
func TestNewUsecase(t *testing.T) {
	dbs := idbtest.Open(t)
	uc, err := NewUsecase(&app.App{DB: dbs})
	require.NoError(t, err)

	ctx := idbtest.Context(t, 1)
	require.NoError(t, iscope.Public.Use(iscope.WithManager(ctx, dbs), func(ctx context.Context) error {
		_, err = uc.FindForLogin(ctx, "13800000000")
		require.ErrorIs(t, err, biz.ErrNotFound)
		_, err = uc.GetAccount(ctx, 1)
		require.ErrorIs(t, err, biz.ErrNotFound)
		return nil
	}))
}

// TestNewUsecaseNoDatabase 检查应用没配数据库时 NewUsecase 返回错误。
func TestNewUsecaseNoDatabase(t *testing.T) {
	_, err := NewUsecase(&app.App{})
	require.Error(t, err)
}
