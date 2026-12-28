package mdb_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// TestBorrowDefaultWrite 检查独立库和同一实例上的库都固定到一条连接。临时表只有这条连接看得见。
func TestBorrowDefaultWrite(t *testing.T) {
	for _, name := range []string{"direct", "registered"} {
		t.Run(name, func(t *testing.T) {
			target := mdb.Target{Group: "business", Conn: "default"}
			var names []string
			if name == "registered" {
				target.Database = "shop"
				names = []string{"shop"}
			}
			m := newSQLiteManager(t, 2, names...)
			pool := sqlDB(t, m.MustConn(target.Group, target.Conn))
			db, release, err := m.Borrow(t.Context(), target)
			require.NoError(t, err)
			defer release()
			assert.Equal(t, 1, pool.Stats().InUse)
			require.NoError(t, db.Exec("CREATE TEMP TABLE memos (id INTEGER PRIMARY KEY, text TEXT)").Error)
			require.NoError(t, db.Create(&memo{Text: "first"}).Error)
			err = db.Transaction(func(tx *gorm.DB) error {
				require.NoError(t, tx.Create(&memo{Text: "second"}).Error)
				return assert.AnError
			})
			require.ErrorIs(t, err, assert.AnError)
			var rows []memo
			require.NoError(t, db.Find(&rows).Error)
			assert.Equal(t, []memo{{ID: 1, Text: "first"}}, rows)
			release()
			assert.Zero(t, pool.Stats().InUse)
			require.ErrorIs(t, db.Exec("SELECT 1").Error, sql.ErrConnDone)
		})
	}
}
