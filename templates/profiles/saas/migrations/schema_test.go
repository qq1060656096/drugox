package migrations_test

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mmigrate"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/migrations"
)

// 迁移的两个分组，也是配置里 database 下的名字：公共库和业务库。
const (
	sharedGroup   = "default"
	businessGroup = "business"
)

// now 是测试写进各个时间列的时刻，精确到微秒：各种数据库的时间列都存得下。
var now = time.Date(2026, 12, 24, 5, 6, 7, 123456000, time.UTC)

// row 是一行里要写的列：列名 → 值。值是 int64、string 或 time.Time，读回来时按它的类型读。
type row map[string]any

// open 建一个临时的公共库和一个临时的业务库，执行两个分组的迁移，返回两个库的连接。
func open(t *testing.T) (shared, business *gorm.DB) {
	t.Helper()
	dbs, err := mdb.New(t.Context(), mdb.Config{
		sharedGroup:   {"default": idbtest.Conn(t, "default")},
		businessGroup: {"shop_biz_01": idbtest.Conn(t, "shop_biz_01")},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dbs.Close()) })
	m := mmigrate.New(dbs, migrations.FS)
	for _, group := range []string{sharedGroup, businessGroup} {
		require.NoError(t, m.Up(t.Context(), mmigrate.Filter{Group: group}))
	}
	return dbs.MustDefault().DB(), dbs.MustConn(businessGroup, "shop_biz_01").DB()
}

// insert 往表 table 插入一行 r，没写的列用默认值或 NULL。
func insert(db *gorm.DB, table string, r row) error {
	columns := slices.Sorted(maps.Keys(r))
	values := make([]any, len(columns))
	for i, c := range columns {
		values[i] = r[c]
	}
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(columns)), ", ")
	return db.Exec("INSERT INTO "+table+" ("+strings.Join(columns, ", ")+") VALUES ("+marks+")", values...).Error
}

// read 读出表 table 里列 key 等于 value 的那一行的列 column。
func read[T any](t *testing.T, db *gorm.DB, table, column, key string, value any) T {
	t.Helper()
	var got T
	res := db.Raw("SELECT "+column+" FROM "+table+" WHERE "+key+" = ?", value).Scan(&got)
	require.NoError(t, res.Error, "%s.%s", table, column)
	require.EqualValues(t, 1, res.RowsAffected, "%s.%s", table, column)
	return got
}

// count 返回表 table 的行数。
func count(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Raw("SELECT COUNT(*) FROM "+table).Scan(&n).Error)
	return n
}

// blanks 返回表 table 里列 column 是空串的行数；Oracle 把空串存成 NULL，也算。
func blanks(t *testing.T, db *gorm.DB, table, column string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Raw("SELECT COUNT(*) FROM "+table+" WHERE "+column+" = '' OR "+column+" IS NULL").Scan(&n).Error)
	return n
}

// TestTables 往每张表插入一行再读回来：写进去的值不变，时间是同一时刻，没写的列是迁移里定的默认值。
func TestTables(t *testing.T) {
	shared, business := open(t)
	hash := strings.Repeat("0123456789abcdef", 4)
	tests := []struct {
		db       *gorm.DB
		table    string
		key      string           // 用来找回这一行的列，它的值在表里只有一个
		row      row              // 写进去的列
		defaults map[string]int64 // 没写的列的默认值
	}{
		{shared, "sequence", "name", row{
			"tenant_id": int64(7), "name": "account_code", "prefix": "A", "separator_char": "-",
			"created_at": now, "updated_at": now,
		}, map[string]int64{"current_value": 0, "pad_width": 6}},
		{business, "sequence", "name", row{
			"tenant_id": int64(7), "name": "order_code", "prefix": "SO", "separator_char": "-",
			"created_at": now, "updated_at": now,
		}, map[string]int64{"current_value": 0, "pad_width": 6}},
		{shared, "verification_code", "contact", row{
			"contact_type": int64(1), "contact": "+8613800000001", "purpose": int64(1), "code_hash": hash,
			"expires_at": now.Add(10 * time.Minute), "used_at": now.Add(time.Minute), "created_at": now,
		}, map[string]int64{"fail_count": 0}},
		{shared, "verification_contact", "contact", row{"contact": "+8613800000001", "sent_at": now}, nil},
		{shared, "tenant_account", "login_name", row{
			"tenant_id": int64(7), "account_type": int64(1), "login_name": "admin", "code": "00000001",
			"password_hash": "$2a$10$hash", "is_del": int64(1), "deleted_at": now.Add(time.Hour),
			"verified_contact_type": int64(1), "verified_contact": "+8613800000001",
			"created_at": now, "updated_at": now.Add(time.Second),
		}, map[string]int64{"login_name_type": 0, "status": 1, "credential_version": 1}},
		{shared, "tenant", "tenant_code", row{
			"tenant_code": "GS000001", "name": "商家 A", "registrant_contact": "+8613800000001",
			"expires_at": now.AddDate(1, 0, 0), "db_name": "shop_biz_01", "time_zone": "Asia/Shanghai",
			"created_at": now, "updated_at": now.Add(time.Second),
		}, map[string]int64{"status": 1, "is_test": 0}},
		{shared, "business_database", "name", row{
			"name": "shop_biz_01", "host": "db.example.com", "port": int64(3306), "created_at": now, "updated_at": now.Add(time.Second),
		}, map[string]int64{"accept_new_tenant": 0}},
		{shared, "tenant_refresh_token", "token_hash", row{
			"token_hash": hash, "tenant_id": int64(7), "account_id": int64(9), "chain_id": "01JFVZ3N8Q4R5S6T7V8W9X0Y1Z",
			"expires_at": now.AddDate(0, 0, 30), "used_at": now.Add(time.Hour), "revoked_at": now.Add(2 * time.Hour), "created_at": now,
		}, map[string]int64{"reuse_count": 0}},
		{shared, "app", "app_code", row{
			"app_code": "shop", "app_name": "商城", "created_at": now, "updated_at": now.Add(time.Second),
		}, map[string]int64{"sort": 0, "charge_type": 1, "status": 1}},
		{shared, "app_dependency", "app_id", row{"app_id": int64(2), "depends_on_app_id": int64(1), "created_at": now}, nil},
		{shared, "tenant_app", "tenant_id", row{
			"tenant_id": int64(7), "app_id": int64(1), "expires_at": now.AddDate(1, 0, 0),
			"created_at": now, "updated_at": now.Add(time.Second),
		}, map[string]int64{"status": 1}},
		{shared, "tenant_role", "code", row{
			"tenant_id": int64(7), "type": int64(2), "audience": int64(1), "code": "service", "name": "客服",
			"created_at": now, "updated_at": now.Add(time.Second),
		}, map[string]int64{"app_id": 0}},
		{shared, "tenant_account_role", "account_id", row{
			"tenant_id": int64(7), "account_id": int64(9), "role_id": int64(3), "created_at": now,
		}, nil},
		{shared, "tenant_employee", "account_id", row{
			"tenant_id": int64(7), "account_id": int64(9), "name": "张三", "mobile": "+8613800000001",
			"email": "zhangsan@example.com", "position": "店长", "created_at": now, "updated_at": now.Add(time.Second),
		}, map[string]int64{"is_del": 0}},
		{business, "goods", "name", row{
			"tenant_id": int64(7), "name": "苹果", "created_at": now, "updated_at": now.Add(time.Second),
		}, map[string]int64{"price": 0, "status": 1}},
	}
	for _, tt := range tests {
		group := sharedGroup
		if tt.db == business {
			group = businessGroup
		}
		t.Run(group+"/"+tt.table, func(t *testing.T) {
			require.NoError(t, insert(tt.db, tt.table, tt.row))
			value := tt.row[tt.key]
			for column, want := range tt.row {
				switch want := want.(type) {
				case int64:
					assert.Equal(t, want, read[int64](t, tt.db, tt.table, column, tt.key, value), column)
				case string:
					assert.Equal(t, want, read[string](t, tt.db, tt.table, column, tt.key, value), column)
				case time.Time:
					got := read[time.Time](t, tt.db, tt.table, column, tt.key, value)
					assert.True(t, want.Equal(got), "%s: want %s, got %s", column, want, got)
				default:
					require.Fail(t, "unexpected type", "%s is %T", column, want)
				}
			}
			for column, want := range tt.defaults {
				assert.Equal(t, want, read[int64](t, tt.db, tt.table, column, tt.key, value), "default of %s", column)
			}
		})
	}
}

// TestTenantCodeSequence 检查迁移插入的号段 tenant_code：全平台共用（租户 0），还没发过号，时间读得回来而且是现在。
func TestTenantCodeSequence(t *testing.T) {
	shared, _ := open(t)
	const table, key, name = "sequence", "name", "tenant_code"
	assert.Zero(t, read[int64](t, shared, table, "tenant_id", key, name))
	assert.Equal(t, "GS", read[string](t, shared, table, "prefix", key, name))
	assert.Zero(t, read[int64](t, shared, table, "current_value", key, name))
	assert.Equal(t, int64(6), read[int64](t, shared, table, "pad_width", key, name))
	for _, column := range []string{"created_at", "updated_at"} {
		// 容得下数据库服务器的时钟不太准；没按 UTC 写时会差出几个小时
		assert.WithinDuration(t, time.Now(), read[time.Time](t, shared, table, column, key, name), 30*time.Minute, column)
		if shared.Name() == "oracle" {
			// 存时区名（如 UTC）时，客户端和服务器的时区文件版本不同就读不出来，报 ORA-01805
			assert.Equal(t, "+00:00", read[string](t, shared, table, "TO_CHAR("+column+", 'TZR')", key, name), "%s stores an offset", column)
		}
	}
}

// TestRegistrantContactUnique 检查一个手机号只能注册一家租户，没有注册人的租户不限。
func TestRegistrantContactUnique(t *testing.T) {
	shared, _ := open(t)
	add := func(code string, contact any) error {
		r := row{"tenant_code": code, "name": code, "time_zone": "Asia/Shanghai", "created_at": now, "updated_at": now}
		if contact != nil {
			r["registrant_contact"] = contact
		}
		return insert(shared, "tenant", r)
	}
	require.NoError(t, add("A", nil))
	require.NoError(t, add("B", nil), "tenants without a registrant do not conflict")
	require.NoError(t, add("C", "+8613800000001"))
	require.NoError(t, add("D", "+8613800000002"))
	require.Error(t, add("E", "+8613800000001"), "one contact registers one tenant")
	require.Error(t, add("A", nil), "tenant codes are unique")
	assert.EqualValues(t, 4, count(t, shared, "tenant"))
}

// account 返回租户 tenantID 的一个内部账号，登录名是 user 加 code；contact 为空时不写 verified_contact。
func account(tenantID int64, code, contact string) row {
	r := row{
		"tenant_id": tenantID, "account_type": int64(1), "login_name": "user" + code, "code": code,
		"created_at": now, "updated_at": now,
	}
	if contact != "" {
		r["verified_contact_type"], r["verified_contact"] = int64(1), contact
	}
	return r
}

// TestVerifiedContactUnique 检查同一家、同一种类型的账号里验证过的手机号不重复，没验过的账号不限；
// 别家可以用同一个号，账号删掉后号可以再用。
func TestVerifiedContactUnique(t *testing.T) {
	shared, _ := open(t)
	const contact = "+8613800000001"
	add := func(r row) error { return insert(shared, "tenant_account", r) }
	require.NoError(t, add(account(1, "1", "")))
	require.NoError(t, add(account(1, "2", "")), "accounts without a verified contact do not conflict")
	require.NoError(t, add(account(1, "3", contact)))
	require.Error(t, add(account(1, "4", contact)), "a verified contact belongs to one account of a tenant")
	require.NoError(t, add(account(2, "1", contact)), "another tenant can use the same contact")

	require.NoError(t, shared.Exec("UPDATE tenant_account SET is_del = account_id, deleted_at = ? WHERE tenant_id = ? AND code = ?", now, 1, "3").Error)
	require.NoError(t, add(account(1, "4", contact)), "a deleted account gives up its contact")
	assert.EqualValues(t, 5, count(t, shared, "tenant_account"))
}

// TestAccountDeletedCheck 检查 is_del 和 deleted_at 要一起改，只改一个被约束 ck_tenant_account_deleted 拦住。
func TestAccountDeletedCheck(t *testing.T) {
	shared, _ := open(t)
	require.NoError(t, insert(shared, "tenant_account", account(1, "1", "")))
	assert.Zero(t, read[int64](t, shared, "tenant_account", "is_del", "code", "1"), "a new account is not deleted")

	require.Error(t, shared.Exec("UPDATE tenant_account SET is_del = account_id WHERE code = ?", "1").Error, "is_del alone")
	require.Error(t, shared.Exec("UPDATE tenant_account SET deleted_at = ? WHERE code = ?", now, "1").Error, "deleted_at alone")
	require.NoError(t, shared.Exec("UPDATE tenant_account SET is_del = account_id, deleted_at = ? WHERE code = ?", now, "1").Error)
	require.Error(t, shared.Exec("UPDATE tenant_account SET is_del = 0 WHERE code = ?", "1").Error, "restoring clears deleted_at too")
	require.NoError(t, shared.Exec("UPDATE tenant_account SET is_del = 0, deleted_at = NULL WHERE code = ?", "1").Error)
}

// TestAppUnique 检查应用编码不重复、一家租户的一个应用只开通一次、一条依赖只记一次。
func TestAppUnique(t *testing.T) {
	shared, _ := open(t)
	app := func(code string) error {
		return insert(shared, "app", row{"app_code": code, "app_name": code, "created_at": now, "updated_at": now})
	}
	require.NoError(t, app("shop"))
	require.NoError(t, app("coupon"))
	require.Error(t, app("shop"), "app codes are unique")

	open := func(tenantID, appID int64) error {
		return insert(shared, "tenant_app", row{"tenant_id": tenantID, "app_id": appID, "created_at": now, "updated_at": now})
	}
	require.NoError(t, open(1, 1))
	require.NoError(t, open(2, 1))
	require.NoError(t, open(1, 2))
	require.Error(t, open(1, 1), "a tenant has an app once")

	depend := func(appID, dependsOnID int64) error {
		return insert(shared, "app_dependency", row{"app_id": appID, "depends_on_app_id": dependsOnID, "created_at": now})
	}
	require.NoError(t, depend(2, 1))
	require.Error(t, depend(2, 1), "a dependency is recorded once")
}

// TestRoleUnique 检查同一家、同一种 audience 里角色编码不重复，换租户、换 audience 可以重复，没写的名字是空串；
// 同一个账号的同一个角色只记一次。
func TestRoleUnique(t *testing.T) {
	shared, _ := open(t)
	role := func(tenantID, audience int64, code string) error {
		return insert(shared, "tenant_role", row{
			"tenant_id": tenantID, "type": int64(2), "audience": audience, "code": code, "created_at": now, "updated_at": now,
		})
	}
	require.NoError(t, role(1, 1, "service"))
	require.NoError(t, role(1, 1, "cashier"))
	require.Error(t, role(1, 1, "service"), "a tenant has a code once per audience")
	require.NoError(t, role(2, 1, "service"), "another tenant can use the same code")
	require.NoError(t, role(1, 2, "service"), "another audience can use the same code")
	assert.EqualValues(t, 4, blanks(t, shared, "tenant_role", "name"), "the name is empty by default")

	assign := func(accountID, roleID int64) error {
		return insert(shared, "tenant_account_role", row{
			"tenant_id": int64(1), "account_id": accountID, "role_id": roleID, "created_at": now,
		})
	}
	require.NoError(t, assign(1, 1))
	require.NoError(t, assign(1, 2), "an account has several roles")
	require.NoError(t, assign(2, 1), "a role goes to several accounts")
	require.Error(t, assign(1, 1), "an account has a role once")
}

// employee 返回租户 1 的账号 accountID 对应的员工。
func employee(accountID int64) row {
	return row{"tenant_id": int64(1), "account_id": accountID, "name": "张三", "created_at": now, "updated_at": now}
}

// TestEmployeeUnique 检查一个账号只对一个没删的员工，员工删掉后账号可以再对一个员工；没写的联系方式和职务是空串。
func TestEmployeeUnique(t *testing.T) {
	shared, _ := open(t)
	add := func(accountID int64) error { return insert(shared, "tenant_employee", employee(accountID)) }
	require.NoError(t, add(1))
	require.NoError(t, add(2))
	require.Error(t, add(1), "an account belongs to one employee")
	for _, column := range []string{"mobile", "email", "position"} {
		assert.EqualValues(t, 2, blanks(t, shared, "tenant_employee", column), "%s is empty by default", column)
	}

	remove := "UPDATE tenant_employee SET is_del = employee_id, deleted_at = ? WHERE account_id = ? AND is_del = 0"
	require.NoError(t, shared.Exec(remove, now, 1).Error)
	require.NoError(t, add(1), "a deleted employee gives up the account")
	require.NoError(t, shared.Exec(remove, now, 1).Error)
	require.NoError(t, add(1), "deleted employees of an account do not conflict")
	assert.EqualValues(t, 4, count(t, shared, "tenant_employee"))
}

// TestEmployeeDeletedCheck 检查 is_del 和 deleted_at 要一起改，只改一个被约束 ck_tenant_employee_deleted 拦住。
func TestEmployeeDeletedCheck(t *testing.T) {
	shared, _ := open(t)
	require.NoError(t, insert(shared, "tenant_employee", employee(1)))
	assert.Zero(t, read[int64](t, shared, "tenant_employee", "is_del", "account_id", 1), "a new employee is not deleted")

	exec := func(set string, args ...any) error {
		return shared.Exec("UPDATE tenant_employee SET "+set+" WHERE account_id = 1", args...).Error
	}
	require.Error(t, exec("is_del = employee_id"), "is_del alone")
	require.Error(t, exec("deleted_at = ?", now), "deleted_at alone")
	require.NoError(t, exec("is_del = employee_id, deleted_at = ?", now))
	require.Error(t, exec("is_del = 0"), "restoring clears deleted_at too")
	require.NoError(t, exec("is_del = 0, deleted_at = NULL"))
}
