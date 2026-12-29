package mdb_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// TestIsDuplicatedKey 验证能识别主键和唯一索引的冲突，包装过的错误也能识别，原始错误不变。
func TestIsDuplicatedKey(t *testing.T) {
	for _, translate := range []bool{false, true} {
		t.Run(fmt.Sprintf("translate error %t", translate), func(t *testing.T) {
			m := newManager(t, mdb.Config{"biz": {"a": memory()}},
				mdb.WithGormConfig(func(cfg *gorm.Config) { cfg.TranslateError = translate }))
			db := m.MustConn("biz", "a").DB()
			require.NoError(t, db.Exec("CREATE TABLE orders (id INTEGER PRIMARY KEY, no TEXT NOT NULL)").Error)
			require.NoError(t, db.Exec("CREATE UNIQUE INDEX uk_orders_no ON orders (no)").Error)
			require.NoError(t, db.Exec("INSERT INTO orders VALUES (1, 'NO-1')").Error)

			unique := db.Exec("INSERT INTO orders VALUES (2, 'NO-1')").Error
			require.ErrorContains(t, unique, map[bool]string{false: "UNIQUE constraint failed: orders.no", true: "duplicated key"}[translate])
			assert.True(t, mdb.IsDuplicatedKey(db, unique))
			assert.True(t, mdb.IsDuplicatedKey(db, fmt.Errorf("order: create: %w", unique)))
			assert.True(t, mdb.IsDuplicatedKey(db, errors.Join(assert.AnError, unique)))
			assert.True(t, mdb.IsDuplicatedKey(db, db.Exec("INSERT INTO orders VALUES (1, 'NO-2')").Error))

			assert.False(t, mdb.IsDuplicatedKey(db, nil))
			assert.False(t, mdb.IsDuplicatedKey(db, assert.AnError))
			assert.False(t, mdb.IsDuplicatedKey(db, gorm.ErrRecordNotFound))
			assert.False(t, mdb.IsDuplicatedKey(db, db.Exec("INSERT INTO orders VALUES (3, NULL)").Error))
		})
	}
}
