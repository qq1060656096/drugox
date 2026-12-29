package mdb_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

func TestDefaultConnection(t *testing.T) {
	m := newManager(t, mdb.Config{"other": {"default": memory()}, "default": {"read": memory()}})
	_, err := m.Default()
	require.ErrorIs(t, err, mdb.ErrConnNotFound)
	require.Panics(t, func() { m.MustDefault() })
	c, err := m.AddConn(t.Context(), "default", "default", memory())
	require.NoError(t, err)
	got, err := m.Default()
	require.NoError(t, err)
	assert.Same(t, c, got)
	assert.Same(t, m.MustConn("default", "default"), m.MustDefault())
	assert.Equal(t, []string{"default", "other"}, m.Groups())
	names, err := m.Conns("default")
	require.NoError(t, err)
	assert.Equal(t, []string{"default", "read"}, names)
	_, err = m.Conns("unknown")
	require.ErrorIs(t, err, mdb.ErrGroupNotFound)
	require.NoError(t, m.Close())
	_, err = m.Default()
	require.ErrorIs(t, err, mdb.ErrClosed)
	require.Panics(t, func() { m.MustDefault() })
	_, err = m.Conns("default")
	require.ErrorIs(t, err, mdb.ErrClosed)
}

func TestDatabaseBinding(t *testing.T) {
	m := newManager(t, mdb.Config{"default": {"default": memory(), "other": memory()}})
	root := m.MustDefault().DB()
	other := m.MustConn("default", "other").DB()
	parent := t.Context()
	const audit mdb.Database = "audit"
	ctx := mdb.Default.WithDB(parent, root)
	child := audit.WithDB(ctx, other)
	for _, tt := range []struct {
		ctx  context.Context
		role mdb.Database
		want *gorm.DB
	}{
		{ctx, mdb.Default, root}, {child, mdb.Default, root}, {child, audit, other}, {mdb.Default.WithDB(child, other), mdb.Default, other},
	} {
		db, err := tt.role.DB(tt.ctx)
		require.NoError(t, err)
		assert.Same(t, tt.want.Statement.ConnPool, db.Statement.ConnPool)
		assert.Equal(t, tt.ctx, db.Statement.Context)
	}
	for _, unbound := range []context.Context{parent, mdb.Default.WithDB(child, nil)} {
		_, err := mdb.Default.DB(unbound)
		require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
		require.ErrorIs(t, mdb.Default.Transaction(unbound, nil), mdb.ErrDatabaseNotFound)
	}
	_, err := audit.DB(ctx)
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	canceled, cancel := context.WithCancel(child)
	cancel()
	require.ErrorIs(t, mdb.Default.Transaction(canceled, nil), context.Canceled)
}

func TestDatabaseTransaction(t *testing.T) {
	root := newManager(t, mdb.Config{"default": {"default": memory()}}).MustDefault().DB()
	require.NoError(t, root.Exec("CREATE TABLE orders (id INTEGER)").Error)
	const audit mdb.Database = "audit"
	ctx := audit.WithDB(mdb.Default.WithDB(t.Context(), root), root)
	insert := func(ctx context.Context) error {
		db, err := mdb.Default.DB(ctx)
		if err != nil {
			return err
		}
		require.Implements(t, (*gorm.TxCommitter)(nil), db.Statement.ConnPool)
		separate, err := audit.DB(ctx)
		require.NoError(t, err)
		assert.Same(t, root.Statement.ConnPool, separate.Statement.ConnPool)
		return db.Exec("INSERT INTO orders VALUES (1)").Error
	}
	var ended context.Context
	require.ErrorIs(t, mdb.Default.Transaction(ctx, func(tx context.Context) error {
		ended = tx
		require.NoError(t, insert(tx))
		return assert.AnError
	}), assert.AnError)
	stale, err := mdb.Default.DB(ended)
	require.NoError(t, err)
	require.ErrorIs(t, stale.Exec("SELECT 1").Error, sql.ErrTxDone)
	require.NoError(t, mdb.Default.Transaction(ctx, insert))
	require.NoError(t, root.Transaction(func(tx *gorm.DB) error {
		return insert(mdb.Default.WithDB(ctx, tx))
	}))
	db, err := mdb.Default.DB(ctx)
	require.NoError(t, err)
	assert.Same(t, root.Statement.ConnPool, db.Statement.ConnPool)
	var count int64
	require.NoError(t, db.Table("orders").Count(&count).Error)
	assert.Equal(t, int64(2), count)
}
