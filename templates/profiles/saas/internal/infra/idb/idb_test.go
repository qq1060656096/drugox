package idb_test

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
)

// TestTenantID 检查 TenantID 只认大于 0 的整数。
func TestTenantID(t *testing.T) {
	for _, id := range []uint64{1, 1024, 1<<63 - 1} {
		got, err := idb.TenantID(mtenant.WithID(t.Context(), strconv.FormatUint(id, 10)))
		require.NoError(t, err, id)
		assert.Equal(t, id, got)
	}

	_, err := idb.TenantID(t.Context())
	require.ErrorIs(t, err, idb.ErrUnknownTenant)
	require.ErrorIs(t, err, mtenant.ErrNotFound)

	for _, id := range []string{"0", "-1", "007", "1.5", "1a", "shop", "9223372036854775808"} {
		_, err := idb.TenantID(mtenant.WithID(t.Context(), id))
		require.ErrorIs(t, err, idb.ErrUnknownTenant, id)
		require.ErrorIs(t, err, mtenant.ErrInvalidID, id)
	}
}
