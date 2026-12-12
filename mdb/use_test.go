package mdb_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// TestUseNotFound 验证分组或库不在白名单里时直接返回错误，不借连接也不调用 fn。
// 假驱动指向没有服务的端口，如果借了连接会返回连接错误而不是期望的哨兵错误。
func TestUseNotFound(t *testing.T) {
	m := newManager(t, mdb.Config{
		"public":   {"default": fakeConn()},
		"business": {"cluster_1": fakeConn("t1")},
	})
	tests := []struct {
		name     string
		group    string
		database string
		wantErr  error
	}{
		{name: "group does not exist", group: "nope", database: "t1", wantErr: mdb.ErrGroupNotFound},
		{name: "database not registered", group: "business", database: "t2", wantErr: mdb.ErrDatabaseNotFound},
		{name: "database registered in another group", group: "public", database: "t1", wantErr: mdb.ErrDatabaseNotFound},
		{name: "injection string is not in the allowlist", group: "business", database: "t1`; DROP DATABASE `t1", wantErr: mdb.ErrDatabaseNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			err := m.Use(t.Context(), tt.group, tt.database, func(*gorm.DB) error {
				called = true
				return nil
			})
			require.ErrorIs(t, err, tt.wantErr)
			assert.False(t, called)
		})
	}
}

// TestAddDatabase 按顺序执行每一步，验证 AddDatabase 的校验和白名单索引。
func TestAddDatabase(t *testing.T) {
	m := newManager(t, mdb.Config{
		"public": {"default": fakeConn()},
		"business": {
			"cluster_1": fakeConn("t1"),
			"cluster_2": fakeConn("t2"),
		},
		"local": {"default": {Driver: noUseDriverName, DSN: fakeDSN}},
	})
	steps := []struct {
		name     string
		group    string
		conn     string
		database string
		wantErr  error
		wantMsg  string // 非空时检查完整错误信息
	}{
		{name: "register on a connection with db_names", group: "business", conn: "cluster_1", database: "t3"},
		{name: "register on a connection without db_names", group: "public", conn: "default", database: "p1"},
		{name: "another group may have a database with the same name", group: "public", conn: "default", database: "t1"},
		{name: "group does not exist", group: "nope", conn: "cluster_1", database: "t4", wantErr: mdb.ErrGroupNotFound},
		{name: "connection does not exist", group: "business", conn: "nope", database: "t4", wantErr: mdb.ErrConnNotFound},
		{name: "invalid database name", group: "business", conn: "cluster_1", database: "a`b", wantErr: mdb.ErrInvalidName, wantMsg: "mdb: invalid name \"a`b\""},
		{name: "empty database name", group: "business", conn: "cluster_1", database: "", wantErr: mdb.ErrInvalidName},
		{
			name: "database name rejected by the driver", group: "business", conn: "cluster_1", database: rejectedPrefix + "t4",
			wantErr: mdb.ErrInvalidName, wantMsg: `mdb: invalid name "reject_t4": fake: rejected`,
		},
		{
			name: "driver cannot switch databases", group: "local", conn: "default", database: "t4",
			wantErr: mdb.ErrUseNotSupported, wantMsg: `mdb: use not supported by driver "fake_nouse" (local.default)`,
		},
		{
			name: "duplicates a configured database (same connection)", group: "business", conn: "cluster_1", database: "t1",
			wantErr: mdb.ErrDuplicateDatabase, wantMsg: `mdb: duplicate database "t1": already in business.cluster_1`,
		},
		{
			name: "duplicates a configured database (another connection)", group: "business", conn: "cluster_1", database: "t2",
			wantErr: mdb.ErrDuplicateDatabase, wantMsg: `mdb: duplicate database "t2": already in business.cluster_2`,
		},
		{
			name: "duplicates a database registered at runtime", group: "business", conn: "cluster_2", database: "t3",
			wantErr: mdb.ErrDuplicateDatabase, wantMsg: `mdb: duplicate database "t3": already in business.cluster_1`,
		},
	}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			err := m.AddDatabase(st.group, st.conn, st.database)
			if st.wantErr == nil {
				assert.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, st.wantErr)
			if st.wantMsg != "" {
				assert.EqualError(t, err, st.wantMsg)
			}
		})
	}

	// 失败的注册不应改变白名单，成功的注册进入了对应连接
	targets, err := m.Targets("business")
	require.NoError(t, err)
	assert.Equal(t, []mdb.Target{
		{Group: "business", Conn: "cluster_1", Database: "t1"},
		{Group: "business", Conn: "cluster_1", Database: "t3"},
		{Group: "business", Conn: "cluster_2", Database: "t2"},
	}, targets)
}
