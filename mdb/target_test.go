package mdb_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
)

func TestTargets(t *testing.T) {
	m := newManager(t, mdb.Config{
		"public": {"default": fakeConn()},
		"business": {
			"cluster_2": fakeConn("t5", "t3"),
			"cluster_1": fakeConn("t2", "t1"),
			"cluster_3": fakeConn(),
		},
		"empty_dbs": {"c1": fakeConn(), "c2": fakeConn()},
	})
	tests := []struct {
		name    string
		group   string
		want    []mdb.Target
		wantErr error
	}{
		{
			name:  "a single-database connection yields one target with empty Database",
			group: "public",
			want:  []mdb.Target{{Group: "public", Conn: "default"}},
		},
		{
			name:  "a connection with databases yields one target per database, sorted by connection and database name",
			group: "business",
			want: []mdb.Target{
				{Group: "business", Conn: "cluster_1", Database: "t1"},
				{Group: "business", Conn: "cluster_1", Database: "t2"},
				{Group: "business", Conn: "cluster_2", Database: "t3"},
				{Group: "business", Conn: "cluster_2", Database: "t5"},
				{Group: "business", Conn: "cluster_3"},
			},
		},
		{
			name:  "multiple single-database connections",
			group: "empty_dbs",
			want:  []mdb.Target{{Group: "empty_dbs", Conn: "c1"}, {Group: "empty_dbs", Conn: "c2"}},
		},
		{name: "group does not exist", group: "nope", wantErr: mdb.ErrGroupNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := m.Targets(tt.group)
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
		})
	}

	t.Run("after AddDatabase", func(t *testing.T) {
		require.NoError(t, m.AddDatabase("business", "cluster_3", "t4"))
		require.NoError(t, m.AddDatabase("business", "cluster_1", "t0"))
		got, err := m.Targets("business")
		require.NoError(t, err)
		assert.Equal(t, []mdb.Target{
			{Group: "business", Conn: "cluster_1", Database: "t0"},
			{Group: "business", Conn: "cluster_1", Database: "t1"},
			{Group: "business", Conn: "cluster_1", Database: "t2"},
			{Group: "business", Conn: "cluster_2", Database: "t3"},
			{Group: "business", Conn: "cluster_2", Database: "t5"},
			{Group: "business", Conn: "cluster_3", Database: "t4"}, // 注册了库之后不再有 Database 为空的目标
		}, got)
	})
}

func TestTargetDSN(t *testing.T) {
	m := newManager(t, mdb.Config{
		"public": {"default": {Driver: fakeDriverName, DSN: "root@tcp(127.0.0.1:1)/public"}},
		"business": {
			"cluster_1": fakeConn("t1"),
			"cluster_2": fakeConn("t2"),
		},
	})
	tests := []struct {
		name    string
		target  mdb.Target
		want    string
		wantErr error
	}{
		{name: "empty Database returns the original DSN", target: mdb.Target{Group: "public", Conn: "default"}, want: "root@tcp(127.0.0.1:1)/public"},
		{name: "driver swaps in the target database", target: mdb.Target{Group: "business", Conn: "cluster_1", Database: "t1"}, want: fakeDSN + "|t1"},
		{name: "database not registered", target: mdb.Target{Group: "business", Conn: "cluster_1", Database: "t9"}, wantErr: mdb.ErrDatabaseNotFound},
		{name: "database registered on another connection", target: mdb.Target{Group: "business", Conn: "cluster_1", Database: "t2"}, wantErr: mdb.ErrDatabaseNotFound},
		{name: "group does not exist", target: mdb.Target{Group: "nope", Conn: "cluster_1"}, wantErr: mdb.ErrGroupNotFound},
		{name: "connection does not exist", target: mdb.Target{Group: "business", Conn: "nope"}, wantErr: mdb.ErrConnNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := m.TargetDSN(tt.target)
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
		})
	}

	// Targets 返回的每个目标都能取到 DSN
	targets, err := m.Targets("business")
	require.NoError(t, err)
	for _, tg := range targets {
		_, err := m.TargetDSN(tg)
		assert.NoError(t, err, tg)
	}
}
