package isequence_test

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/isequence"
)

// now 是测试传给 Define、Next 的时刻，精确到微秒：各种数据库的时间列都存得下。
var now = time.Date(2026, 12, 24, 5, 6, 7, 123456000, time.UTC)

// accountRule 返回租户 tenantID 的账号编号的号段：没有前缀，8 位。
func accountRule(tenantID uint64) isequence.Rule {
	return isequence.Rule{TenantID: tenantID, Name: isequence.AccountCode, PadWidth: 8}
}

// define 在自己的事务里建号段 r。
func define(t *testing.T, db *gorm.DB, r isequence.Rule) {
	t.Helper()
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return isequence.Define(tx, r, now) }))
}

// issue 在自己的事务里领一个编号。
func issue(db *gorm.DB, tenantID uint64, name string) (code string, err error) {
	err = db.Transaction(func(tx *gorm.DB) error {
		code, err = isequence.Next(tx, tenantID, name, now)
		return err
	})
	return code, err
}

// next 同 issue，领不到时测试失败。
func next(t *testing.T, db *gorm.DB, tenantID uint64, name string) string {
	t.Helper()
	code, err := issue(db, tenantID, name)
	require.NoError(t, err)
	return code
}

// TestNext 检查依次领号：序号从 1 开始、每次加一，编号按号段的前缀、分隔符和位数拼。
func TestNext(t *testing.T) {
	_, db := idbtest.Open(t)
	order := isequence.Rule{TenantID: 7, Name: "order_code", Prefix: "SO", Separator: "-", PadWidth: 4}
	plain := isequence.Rule{TenantID: 7, Name: "plain_code"}
	for _, r := range []isequence.Rule{accountRule(7), order, plain} {
		define(t, db, r)
	}
	tests := []struct {
		name     string
		tenantID uint64
		sequence string
		want     []string
	}{
		{"tenant code from the migration", 0, isequence.TenantCode, []string{"GS000001", "GS000002", "GS000003"}},
		{"no prefix", 7, isequence.AccountCode, []string{"00000001", "00000002", "00000003"}},
		{"prefix and separator", 7, order.Name, []string{"SO-0001", "SO-0002", "SO-0003"}},
		{"no padding", 7, plain.Name, []string{"1", "2", "3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.want {
				assert.Equal(t, want, next(t, db, tt.tenantID, tt.sequence))
			}
		})
	}
}

// TestNextTwiceInTransaction 检查一个事务里连领两个，后一个接着前一个。
func TestNextTwiceInTransaction(t *testing.T) {
	_, db := idbtest.Open(t)
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		for _, want := range []string{"GS000001", "GS000002"} {
			code, err := isequence.Next(tx, 0, isequence.TenantCode, now)
			if err != nil {
				return err
			}
			assert.Equal(t, want, code)
		}
		return nil
	}))
	assert.Equal(t, "GS000003", next(t, db, 0, isequence.TenantCode))
}

// TestNextPerTenant 检查两家租户同名的号段各数各的。
func TestNextPerTenant(t *testing.T) {
	_, db := idbtest.Open(t)
	define(t, db, accountRule(1))
	define(t, db, accountRule(2))

	assert.Equal(t, "00000001", next(t, db, 1, isequence.AccountCode))
	assert.Equal(t, "00000002", next(t, db, 1, isequence.AccountCode))
	assert.Equal(t, "00000001", next(t, db, 2, isequence.AccountCode), "another tenant starts from its own first number")
	assert.Equal(t, "00000003", next(t, db, 1, isequence.AccountCode))
}

// TestNextRollback 检查事务回滚后号退回去，再领拿到的还是同一个。
func TestNextRollback(t *testing.T) {
	_, db := idbtest.Open(t)
	assert.Equal(t, "GS000001", next(t, db, 0, isequence.TenantCode))

	errAbort := errors.New("abort")
	var lost string
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		if lost, err = isequence.Next(tx, 0, isequence.TenantCode, now); err != nil {
			return err
		}
		return errAbort
	})
	require.ErrorIs(t, err, errAbort)
	assert.Equal(t, "GS000002", lost)

	assert.Equal(t, "GS000002", next(t, db, 0, isequence.TenantCode), "a rolled back number is issued again")
}

// TestNextNotDefined 检查没有号段时返回 ErrNotDefined：别家租户有同名的也不算；
// 出错后同一个事务还能建号段再领。
func TestNextNotDefined(t *testing.T) {
	_, db := idbtest.Open(t)
	define(t, db, accountRule(1))

	for _, tt := range []struct {
		name     string
		tenantID uint64
		sequence string
	}{
		{"unknown name", 1, "unknown"},
		{"defined for another tenant", 2, isequence.AccountCode},
		{"defined for the platform", 1, isequence.TenantCode},
	} {
		t.Run(tt.name, func(t *testing.T) {
			code, err := issue(db, tt.tenantID, tt.sequence)
			require.ErrorIs(t, err, isequence.ErrNotDefined)
			assert.Empty(t, code)
		})
	}

	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		_, err := isequence.Next(tx, 2, isequence.AccountCode, now)
		require.ErrorIs(t, err, isequence.ErrNotDefined)
		if err := isequence.Define(tx, accountRule(2), now); err != nil {
			return err
		}
		code, err := isequence.Next(tx, 2, isequence.AccountCode, now)
		assert.Equal(t, "00000001", code)
		return err
	}))
}

// TestDefined 检查只有建过的号段才算有，按租户和名字区分；同一个事务里刚建的也算。
func TestDefined(t *testing.T) {
	_, db := idbtest.Open(t)
	define(t, db, accountRule(1))
	for _, tt := range []struct {
		name     string
		tenantID uint64
		sequence string
		want     bool
	}{
		{"from the migration", 0, isequence.TenantCode, true},
		{"defined", 1, isequence.AccountCode, true},
		{"another tenant", 2, isequence.AccountCode, false},
		{"another name", 1, isequence.TenantCode, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := isequence.Defined(db, tt.tenantID, tt.sequence)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		if err := isequence.Define(tx, accountRule(2), now); err != nil {
			return err
		}
		got, err := isequence.Defined(tx, 2, isequence.AccountCode)
		assert.True(t, got, "defined in this transaction")
		return err
	}))
}

// TestNextOverWidth 检查序号超过位数时照实写，不截断，也不从头数。
func TestNextOverWidth(t *testing.T) {
	_, db := idbtest.Open(t)
	define(t, db, isequence.Rule{TenantID: 1, Name: "short", Prefix: "S", PadWidth: 1})
	var last string
	for range 11 {
		last = next(t, db, 1, "short")
	}
	assert.Equal(t, "S11", last)
}

// TestNextConcurrently 检查 20 个协程同时各领一个：没有重复，没有空缺。
func TestNextConcurrently(t *testing.T) {
	_, db := idbtest.Open(t)
	const n = 20

	var wg sync.WaitGroup
	codes, errs := make([]string, n), make([]error, n)
	for i := range n {
		wg.Go(func() { codes[i], errs[i] = issue(db, 0, isequence.TenantCode) })
	}
	wg.Wait()

	want := make([]string, n)
	for i := range n {
		require.NoError(t, errs[i])
		want[i] = fmt.Sprintf("GS%06d", i+1)
	}
	slices.Sort(codes)
	assert.Equal(t, want, codes)
}

// TestDefineTwice 检查同一家租户同名的号段只能建一次，再建返回错误，已经发到几不变。
func TestDefineTwice(t *testing.T) {
	_, db := idbtest.Open(t)
	define(t, db, accountRule(1))
	assert.Equal(t, "00000001", next(t, db, 1, isequence.AccountCode))

	require.Error(t, db.Transaction(func(tx *gorm.DB) error { return isequence.Define(tx, accountRule(1), now) }))
	assert.Equal(t, "00000002", next(t, db, 1, isequence.AccountCode))
}

// TestTimes 检查 Define 写 created_at、updated_at，Next 只改 updated_at；传进来的不是 UTC 时存的还是同一时刻。
func TestTimes(t *testing.T) {
	_, db := idbtest.Open(t)
	read := func(column string) time.Time {
		t.Helper()
		var got time.Time
		require.NoError(t, db.Raw("SELECT "+column+" FROM sequence WHERE tenant_id = ? AND name = ?", 1, isequence.AccountCode).Scan(&got).Error)
		return got
	}
	equal := func(want, got time.Time, column string) {
		t.Helper()
		assert.True(t, want.Equal(got), "%s: want %s, got %s", column, want, got)
	}
	local := now.In(time.FixedZone("UTC+8", 8*60*60))
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return isequence.Define(tx, accountRule(1), local) }))
	equal(now, read("created_at"), "created_at")
	equal(now, read("updated_at"), "updated_at")

	later := local.Add(time.Hour)
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		_, err := isequence.Next(tx, 1, isequence.AccountCode, later)
		return err
	}))
	equal(now, read("created_at"), "created_at")
	equal(later, read("updated_at"), "updated_at")
}
