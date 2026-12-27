package txn_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/txn"
)

// createdAt 是测试里传给 Create 的时刻：带纳秒，存进去要截到微秒。
var createdAt = time.Date(2026, 1, 1, 8, 30, 15, 123456789, time.UTC)

// stored 是从表 tenant_employee 读回来的一行。列在这里另写一遍，不用 txn 包插入用的 record。
type stored struct {
	TenantID  uint64
	AccountID uint64
	Name      string
	Mobile    string
	Email     string
	Position  string
	IsDel     uint64
	DeletedAt *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TestCreate 检查插入的一行：时间用传进来的、截到微秒，空的联系方式读回来是空串；一个账号只能有一个没删的员工。
func TestCreate(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	db := dbs.MustDefault().WithContext(t.Context())

	in := txn.NewEmployee{TenantID: 1, AccountID: 7, Name: "王伟", Position: "经理", Now: createdAt}
	var id uint64
	require.NoError(t, iscope.Public.Transaction(iscope.WithManager(t.Context(), dbs), func(ctx context.Context) error {
		var err error
		id, err = txn.Create(ctx, in)
		return err
	}))
	require.NotZero(t, id)

	var got stored
	require.NoError(t, db.Table("tenant_employee").Where("employee_id = ?", id).Take(&got).Error)
	want := createdAt.Truncate(time.Microsecond)
	assert.True(t, got.CreatedAt.Equal(want), "%s", got.CreatedAt)
	assert.True(t, got.UpdatedAt.Equal(want), "%s", got.UpdatedAt)
	got.CreatedAt, got.UpdatedAt = time.Time{}, time.Time{}
	assert.Equal(t, stored{TenantID: 1, AccountID: 7, Name: "王伟", Position: "经理"}, got)

	err := iscope.Public.Transaction(iscope.WithManager(t.Context(), dbs), func(ctx context.Context) error {
		_, err := txn.Create(ctx, in)
		return err
	})
	require.ErrorContains(t, err, "employees: create employee of account 7 of tenant 1")
}

// TestMissingScope 检查漏传公共库作用域时直接返回错误。
func TestMissingScope(t *testing.T) {
	ctx := t.Context()
	_, err := txn.Create(ctx, txn.NewEmployee{TenantID: 1, AccountID: 1, Name: "Wang", Now: createdAt})
	require.ErrorIs(t, err, iscope.ErrScopeNotFound)
}
