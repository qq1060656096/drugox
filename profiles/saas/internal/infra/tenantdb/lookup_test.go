package tenantdb

import (
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mtenant"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"testing"
)

func TestUseLookupErrors(t *testing.T) {
	ctx := mtenant.WithID(t.Context(), "shop")
	for _, tc := range []struct {
		name    string
		cfg     mdb.Config
		want    error
		unknown bool
	}{{"unregistered database", mdb.Config{Group: {}}, mdb.ErrDatabaseNotFound, true}, {"missing group", nil, mdb.ErrGroupNotFound, false}} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, err := mdb.New(tc.cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, mgr.Close()) })
			err = New(mgr).Use(ctx, func(*gorm.DB) error { t.Fatal("unexpected callback"); return nil })
			require.ErrorIs(t, err, tc.want)
			if tc.unknown {
				require.ErrorIs(t, err, ErrUnknownTenant)
			} else {
				require.NotErrorIs(t, err, ErrUnknownTenant)
			}
		})
	}
}
