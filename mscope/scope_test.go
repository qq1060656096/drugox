package mscope_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mscope"
)

func TestScope(t *testing.T) {
	public, business := new(gorm.DB), new(gorm.DB)
	publicTarget := mscope.Target{Group: "default", Conn: "default"}
	businessTarget := mscope.Target{Group: "business", Conn: "cluster_1", Database: "shop_1"}

	s := mscope.New()
	require.NoError(t, s.Add("default", publicTarget, public))
	require.NoError(t, s.Add("business", businessTarget, business))

	for name, want := range map[string]struct {
		target mscope.Target
		db     *gorm.DB
	}{
		"default":  {publicTarget, public},
		"business": {businessTarget, business},
	} {
		t.Run(name, func(t *testing.T) {
			assert.True(t, s.Has(name))
			db, err := s.DB(name)
			require.NoError(t, err)
			assert.Same(t, want.db, db)
			target, err := s.Target(name)
			require.NoError(t, err)
			assert.Equal(t, want.target, target)
		})
	}
}

func TestScopeNotFound(t *testing.T) {
	s := mscope.New()
	assert.False(t, s.Has("business"))

	db, err := s.DB("business")
	require.ErrorIs(t, err, mscope.ErrDatabaseNotFound)
	require.EqualError(t, err, `mscope: database not found: "business"`)
	assert.Nil(t, db)

	target, err := s.Target("business")
	require.ErrorIs(t, err, mscope.ErrDatabaseNotFound)
	assert.Zero(t, target)
}

func TestAddInvalid(t *testing.T) {
	s := mscope.New()

	err := s.Add("", mscope.Target{}, new(gorm.DB))
	require.ErrorIs(t, err, mscope.ErrInvalidDatabase)
	assert.False(t, s.Has(""))

	err = s.Add("default", mscope.Target{}, nil)
	require.ErrorIs(t, err, mscope.ErrInvalidDatabase)
	assert.False(t, s.Has("default"))
}

func TestAddDuplicate(t *testing.T) {
	first := new(gorm.DB)
	target := mscope.Target{Group: "business", Conn: "shop_1"}
	s := mscope.New()
	require.NoError(t, s.Add("business", target, first))

	err := s.Add("business", mscope.Target{Group: "business", Conn: "shop_2"}, new(gorm.DB))
	require.ErrorIs(t, err, mscope.ErrDuplicateDatabase)
	require.EqualError(t, err, `mscope: duplicate database "business"`)

	// 原来的不变
	db, err := s.DB("business")
	require.NoError(t, err)
	assert.Same(t, first, db)
	got, err := s.Target("business")
	require.NoError(t, err)
	assert.Equal(t, target, got)
}

// Target 是别名，不是新类型：Manager.Targets 返回的 mdb.Target 不用转换就能传给 Add。
func TestTargetIsAlias(t *testing.T) {
	assert.IsType(t, mdb.Target{}, mscope.Target{})
}
