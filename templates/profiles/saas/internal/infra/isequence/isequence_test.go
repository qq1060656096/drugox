package isequence_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	tenantdbtest "github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/isequence"
)

// now 是测试传给 Define、Next 的时刻，精确到微秒：各种数据库的时间列都存得下。
var now = time.Date(2026, 12, 24, 5, 6, 7, 123456000, time.UTC)

// open 返回绑定临时公共库的 ctx，每次调用 Transaction 都会独立开启事务。
func open(t *testing.T) context.Context {
	t.Helper()
	dbs, _ := idbtest.Open(t)
	return idb.Public.WithDB(t.Context(), dbs.MustDefault().DB())
}

// accountRule 返回租户 tenantID 的账号编号的号段：没有前缀，8 位。
func accountRule(tenantID uint64) isequence.Rule {
	return isequence.Rule{TenantID: tenantID, Name: isequence.AccountCode, PadWidth: 8}
}

// define 在自己的事务里建号段 r。
func define(t *testing.T, ctx context.Context, r isequence.Rule) {
	t.Helper()
	require.NoError(t, idb.Public.Transaction(ctx, func(ctx context.Context) error { return isequence.Define(ctx, idb.Public, r, now) }))
}

// issue 在自己的事务里领一个编号。
func issue(ctx context.Context, tenantID uint64, name string) (string, error) {
	var code string
	err := idb.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		code, err = isequence.Next(ctx, idb.Public, tenantID, name, now)
		return err
	})
	if err != nil {
		return "", err
	}
	return code, nil
}

// next 同 issue，领不到时测试失败。
func next(t *testing.T, ctx context.Context, tenantID uint64, name string) string {
	t.Helper()
	code, err := issue(ctx, tenantID, name)
	require.NoError(t, err)
	return code
}

// TestNext 检查依次领号：序号从 1 开始、每次加一，编号按号段的前缀、分隔符和位数拼。
func TestNext(t *testing.T) {
	ctx := open(t)
	order := isequence.Rule{TenantID: 7, Name: "order_code", Prefix: "SO", Separator: "-", PadWidth: 4}
	plain := isequence.Rule{TenantID: 7, Name: "plain_code"}
	for _, r := range []isequence.Rule{accountRule(7), order, plain} {
		define(t, ctx, r)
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
				assert.Equal(t, want, next(t, ctx, tt.tenantID, tt.sequence))
			}
		})
	}
}

// TestNextTwiceInTransaction 检查一个事务里连领两个，后一个接着前一个。
func TestNextTwiceInTransaction(t *testing.T) {
	ctx := open(t)
	require.NoError(t, idb.Public.Transaction(ctx, func(ctx context.Context) error {
		for _, want := range []string{"GS000001", "GS000002"} {
			code, err := isequence.Next(ctx, idb.Public, 0, isequence.TenantCode, now)
			if err != nil {
				return err
			}
			assert.Equal(t, want, code)
		}
		return nil
	}))
	assert.Equal(t, "GS000003", next(t, ctx, 0, isequence.TenantCode))
}

// TestNextPerTenant 检查两家租户同名的号段各数各的。
func TestNextPerTenant(t *testing.T) {
	ctx := open(t)
	define(t, ctx, accountRule(1))
	define(t, ctx, accountRule(2))

	assert.Equal(t, "00000001", next(t, ctx, 1, isequence.AccountCode))
	assert.Equal(t, "00000002", next(t, ctx, 1, isequence.AccountCode))
	assert.Equal(t, "00000001", next(t, ctx, 2, isequence.AccountCode), "another tenant starts from its own first number")
	assert.Equal(t, "00000003", next(t, ctx, 1, isequence.AccountCode))
}

// TestNextRollback 检查事务回滚后号退回去，再领拿到的还是同一个。
func TestNextRollback(t *testing.T) {
	ctx := open(t)
	assert.Equal(t, "GS000001", next(t, ctx, 0, isequence.TenantCode))

	errAbort := errors.New("abort")
	var lost string
	err := idb.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		if lost, err = isequence.Next(ctx, idb.Public, 0, isequence.TenantCode, now); err != nil {
			return err
		}
		return errAbort
	})
	require.ErrorIs(t, err, errAbort)
	assert.Equal(t, "GS000002", lost)

	assert.Equal(t, "GS000002", next(t, ctx, 0, isequence.TenantCode), "a rolled back number is issued again")
}

// TestNextNotDefined 检查没有号段时返回 ErrNotDefined：别家租户有同名的也不算；
// 出错后同一个事务还能建号段再领。
func TestNextNotDefined(t *testing.T) {
	ctx := open(t)
	define(t, ctx, accountRule(1))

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
			code, err := issue(ctx, tt.tenantID, tt.sequence)
			require.ErrorIs(t, err, isequence.ErrNotDefined)
			assert.Empty(t, code)
		})
	}

	require.NoError(t, idb.Public.Transaction(ctx, func(ctx context.Context) error {
		_, err := isequence.Next(ctx, idb.Public, 2, isequence.AccountCode, now)
		require.ErrorIs(t, err, isequence.ErrNotDefined)
		if err := isequence.Define(ctx, idb.Public, accountRule(2), now); err != nil {
			return err
		}
		code, err := isequence.Next(ctx, idb.Public, 2, isequence.AccountCode, now)
		assert.Equal(t, "00000001", code)
		return err
	}))
}

// TestDefined 检查只有建过的号段才算有，按租户和名字区分；同一个事务里刚建的也算。
func TestDefined(t *testing.T) {
	ctx := open(t)
	define(t, ctx, accountRule(1))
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
			var got bool
			err := idb.Public.Transaction(ctx, func(ctx context.Context) error {
				var err error
				got, err = isequence.Defined(ctx, idb.Public, tt.tenantID, tt.sequence)
				return err
			})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
	require.NoError(t, idb.Public.Transaction(ctx, func(ctx context.Context) error {
		if err := isequence.Define(ctx, idb.Public, accountRule(2), now); err != nil {
			return err
		}
		got, err := isequence.Defined(ctx, idb.Public, 2, isequence.AccountCode)
		assert.True(t, got, "defined in this transaction")
		return err
	}))
}

// TestNextOverWidth 检查序号超过位数时照实写，不截断，也不从头数。
func TestNextOverWidth(t *testing.T) {
	ctx := open(t)
	define(t, ctx, isequence.Rule{TenantID: 1, Name: "short", Prefix: "S", PadWidth: 1})
	var last string
	for range 11 {
		last = next(t, ctx, 1, "short")
	}
	assert.Equal(t, "S11", last)
}

// TestNextConcurrently 检查 20 个协程同时各领一个：没有重复，没有空缺。
func TestNextConcurrently(t *testing.T) {
	ctx := open(t)
	const n = 20

	var wg sync.WaitGroup
	codes, errs := make([]string, n), make([]error, n)
	for i := range n {
		wg.Go(func() { codes[i], errs[i] = issue(ctx, 0, isequence.TenantCode) })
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
	ctx := open(t)
	define(t, ctx, accountRule(1))
	assert.Equal(t, "00000001", next(t, ctx, 1, isequence.AccountCode))

	require.Error(t, idb.Public.Transaction(ctx, func(ctx context.Context) error { return isequence.Define(ctx, idb.Public, accountRule(1), now) }))
	assert.Equal(t, "00000002", next(t, ctx, 1, isequence.AccountCode))
}

// TestTimes 检查 Define 写 created_at、updated_at，Next 只改 updated_at；传进来的不是 UTC 时存的还是同一时刻。
func TestTimes(t *testing.T) {
	dbs, db := idbtest.Open(t)
	ctx := idb.Public.WithDB(t.Context(), dbs.MustDefault().DB())
	read := func(column string) time.Time {
		t.Helper()
		var got time.Time
		require.NoError(t, db.WithContext(ctx).Raw("SELECT "+column+" FROM sequence WHERE tenant_id = ? AND name = ?", 1, isequence.AccountCode).Scan(&got).Error)
		return got
	}
	equal := func(want, got time.Time, column string) {
		t.Helper()
		assert.True(t, want.Equal(got), "%s: want %s, got %s", column, want, got)
	}
	local := now.In(time.FixedZone("UTC+8", 8*60*60))
	require.NoError(t, idb.Public.Transaction(ctx, func(ctx context.Context) error { return isequence.Define(ctx, idb.Public, accountRule(1), local) }))
	equal(now, read("created_at"), "created_at")
	equal(now, read("updated_at"), "updated_at")

	later := local.Add(time.Hour)
	require.NoError(t, idb.Public.Transaction(ctx, func(ctx context.Context) error {
		_, err := isequence.Next(ctx, idb.Public, 1, isequence.AccountCode, later)
		return err
	}))
	equal(now, read("created_at"), "created_at")
	equal(later, read("updated_at"), "updated_at")
}

// TestMissingDatabase 检查漏传事务时直接返回错误。
func TestMissingDatabase(t *testing.T) {
	ctx := t.Context()
	require.ErrorIs(t, isequence.Define(ctx, idb.Public, accountRule(1), now), mdb.ErrDatabaseNotFound)
	_, err := isequence.Defined(ctx, idb.Public, 1, isequence.AccountCode)
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	_, err = isequence.Next(ctx, idb.Public, 0, isequence.TenantCode, now)
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
}

// TestBusinessSequence 检查同时绑定两个库时，领号和用号的记录都在当前业务库的事务中。
// 公共库和业务库故意定义同名号段，前缀不同，两个计数都要独立。
func TestBusinessSequence(t *testing.T) {
	dbs := tenantdbtest.Open(t)
	tenantdbtest.Seed(t, dbs)
	ctx := idb.Public.WithDB(tenantdbtest.Context(t, 1), dbs.MustDefault().DB())
	ctx, err := idb.WithBusiness(ctx, dbs, idb.BusinessConfig{})
	require.NoError(t, err)
	const name = "order_code"
	rule := isequence.Rule{TenantID: 1, Name: name, Prefix: "P", PadWidth: 3}
	define(t, ctx, rule)
	rule.Prefix = "B"
	require.NoError(t, idb.Business.Transaction(ctx, func(ctx context.Context) error {
		return isequence.Define(ctx, idb.Business, rule, now)
	}))

	// 只绑定根句柄时不能领号。业务库的号段也不能跨租户访问。
	_, err = isequence.Next(ctx, idb.Business, 1, name, now)
	require.ErrorIs(t, err, isequence.ErrTransactionRequired)
	require.NoError(t, idb.Business.Transaction(ctx, func(ctx context.Context) error {
		defined, err := isequence.Defined(ctx, idb.Business, 1, name)
		require.NoError(t, err)
		assert.True(t, defined)
		_, err = isequence.Next(ctx, idb.Business, 2, name, now)
		require.ErrorIs(t, err, idb.ErrTenantChanged)
		return nil
	}))

	// 用测试自己的表记录领到的号。第一次写入后回滚，重试时应拿到相同的编号。
	db, err := idb.Business.DB(ctx)
	require.NoError(t, err)
	require.NoError(t, db.Exec("CREATE TABLE isequence_codes (code VARCHAR(64) NOT NULL)").Error)
	write := func(ctx context.Context, abort bool) error {
		return idb.Business.Transaction(ctx, func(ctx context.Context) error {
			code, err := isequence.Next(ctx, idb.Business, 1, name, now)
			if err != nil {
				return err
			}
			assert.Equal(t, "B001", code)
			db, err := idb.Business.DB(ctx)
			if err != nil {
				return err
			}
			if err := db.Exec("INSERT INTO isequence_codes (code) VALUES (?)", code).Error; err != nil {
				return err
			}
			if abort {
				return assert.AnError
			}
			return nil
		})
	}
	require.ErrorIs(t, write(ctx, true), assert.AnError)
	require.NoError(t, write(ctx, false))
	var codes []string
	require.NoError(t, db.Table("isequence_codes").Pluck("code", &codes).Error)
	assert.Equal(t, []string{"B001"}, codes)
	// 即使外层绑定了业务库，公共库事务也只推进公共库的号段。
	assert.Equal(t, "P001", next(t, ctx, 1, name))
}

// TestNativeTransaction 检查直接用 GORM 开事务时，领号也跟随原生事务回滚。
func TestNativeTransaction(t *testing.T) {
	ctx := open(t)
	db, err := idb.Public.DB(ctx)
	require.NoError(t, err)
	tx := db.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	code, err := isequence.Next(idb.Public.WithDB(ctx, tx), idb.Public, 0, isequence.TenantCode, now)
	require.NoError(t, err)
	require.NoError(t, tx.Rollback().Error)
	assert.Equal(t, code, next(t, ctx, 0, isequence.TenantCode))
}
