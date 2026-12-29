package oracle

import (
	"testing"

	"github.com/godror/godror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// TestMigrationArgs 验证方言带着 mmigrate 用的方法。mmigrate 取不到它时不报错，所以方法名、签名变了要在这里发现；
// 从迁移用的会话上能取到由 mmigrate 的 TestOracleMigrationArgs 验证。
func TestMigrationArgs(t *testing.T) {
	var d gorm.Dialector = dialector{}
	a, ok := d.(interface{ MigrationArgs() []any })
	require.True(t, ok)
	require.Len(t, a.MigrationArgs(), 1)
	assert.IsType(t, godror.WarningAsError(), a.MigrationArgs()[0])
}
