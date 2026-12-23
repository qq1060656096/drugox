package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mmigrate"
)

// TestMigrations 不连数据库检查迁移文件：文件名、序号连续、驱动名、语句和指令，见 mmigrate.Check。
func TestMigrations(t *testing.T) {
	require.NoError(t, mmigrate.Check(FS))
}
