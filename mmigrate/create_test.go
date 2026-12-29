package mmigrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreate(t *testing.T) {
	// 12 月 12 日 07:30 +08:00 即 UTC 12 月 11 日 23:30，日期按 now 自己的时区算
	now := time.Date(2026, 12, 12, 7, 30, 0, 0, time.FixedZone("CST", 8*3600))
	tests := []struct {
		name     string
		dir      string   // 相对于临时目录
		existing []string // 已经存在的文件
		migName  string
		drivers  []string
		want     []string
	}{
		{name: "dir is created", dir: "migrations/default", migName: "create_orders", want: []string{"000001_20261212_create_orders.order._.sql"}},
		{name: "empty dir", dir: ".", migName: "add_order_note_2", want: []string{"000001_20261212_add_order_note_2.order._.sql"}},
		{
			name:    "one file per driver",
			dir:     ".",
			migName: "create_users",
			drivers: []string{"postgres", "mysql"},
			want:    []string{"000001_20261212_create_users.order.postgres.sql", "000001_20261212_create_users.order.mysql.sql"},
		},
		{
			// 专用文件加一个通用文件，给其他数据库用
			name:    "driver and generic files",
			dir:     ".",
			migName: "add_note",
			drivers: []string{"mysql", "_"},
			want:    []string{"000001_20261212_add_note.order.mysql.sql", "000001_20261212_add_note.order._.sql"},
		},
		{
			// 序号接着分组里最大的编，和已有文件的日期、模块、驱动无关
			name:     "next after largest",
			dir:      ".",
			existing: []string{"000001_20261201_create_orders.order.mysql.sql", "000001_20261201_create_orders.order.postgres.sql", "000002_20261215_add_note.user._.sql"},
			migName:  "add_index",
			want:     []string{"000003_20261212_add_index.order._.sql"},
		},
		{
			// 序号有缺口时也只取最大的加 1；缺口在执行时报错
			name:     "gap",
			dir:      ".",
			existing: []string{"000001_20261201_a.user._.sql", "000009_20261201_b.user._.sql"},
			migName:  "c",
			want:     []string{"000010_20261212_c.order._.sql"},
		},
		{
			name: "other files are ignored",
			dir:  ".",
			existing: []string{
				"embed.go", "000004_old.sql", "20261210103000_old.up.sql",
				"000005_20261201_old.mysql.sql", "000002_20261201_a.user._.sql",
			},
			migName: "b",
			want:    []string{"000003_20261212_b.order._.sql"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), tt.dir)
			require.NoError(t, os.MkdirAll(dir, 0o755))
			for _, name := range tt.existing {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("keep"), 0o644))
			}

			paths, err := Create(dir, "order", tt.migName, now, tt.drivers...)
			require.NoError(t, err)
			var names []string
			for _, p := range paths {
				assert.Equal(t, dir, filepath.Dir(p))
				names = append(names, filepath.Base(p))
				data, err := os.ReadFile(p)
				require.NoError(t, err)
				assert.Empty(t, data)
			}
			assert.Equal(t, tt.want, names)

			// 新文件能被读进同一个序号
			f, ok := ParseFile(names[0])
			require.True(t, ok)
			assert.Equal(t, File{Version: f.Version, Date: "20261212", Name: tt.migName, Module: "order", Driver: f.Driver}, f)

			// 只多了这些文件，已有文件不变
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			assert.Len(t, entries, len(tt.existing)+len(tt.want))
			for _, name := range tt.existing {
				data, err := os.ReadFile(filepath.Join(dir, name))
				require.NoError(t, err)
				assert.Equal(t, "keep", string(data), name)
			}
		})
	}
}

func TestCreateInvalidName(t *testing.T) {
	tests := []struct {
		name    string
		module  string
		migName string
		drivers []string
	}{
		{name: "empty", migName: ""},
		{name: "uppercase", migName: "CreateOrders"},
		{name: "hyphen", migName: "create-orders"},
		{name: "space", migName: "create orders"},
		{name: "path", migName: "../create_orders"},
		{name: "non ascii", migName: "订单"},
		{name: "name with dot", migName: "a.b"},
		{name: "empty module", module: "-", migName: "a"},
		{name: "uppercase module", module: "Order", migName: "a"},
		{name: "module starts with digit", module: "1order", migName: "a"},
		{name: "module with dot", module: "order.x", migName: "a"},
		{name: "module too long", module: strings.Repeat("a", maxModuleLen+1), migName: "a"},
		{name: "empty driver", migName: "a", drivers: []string{""}},
		{name: "double underscore driver", migName: "a", drivers: []string{"__"}},
		{name: "duplicate generic", migName: "a", drivers: []string{"_", "mysql", "_"}},
		{name: "uppercase driver", migName: "a", drivers: []string{"MySQL"}},
		{name: "driver with dot", migName: "a", drivers: []string{"my.sql"}},
		{name: "duplicate driver", migName: "a", drivers: []string{"mysql", "postgres", "mysql"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			module := tt.module
			switch module {
			case "":
				module = "order"
			case "-":
				module = ""
			}
			_, err := Create(dir, module, tt.migName, time.Now(), tt.drivers...)
			require.ErrorIs(t, err, ErrInvalidName)

			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			assert.Empty(t, entries)
		})
	}
}

func TestCreateNoVersionLeft(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "999999_20261212_last.order._.sql"), nil, 0o644))

	paths, err := Create(dir, "order", "one_more", time.Now())
	require.EqualError(t, err, "mmigrate: no version left after 999999 in "+dir)
	assert.Empty(t, paths)
}

// TestPlanCreate 检查 PlanCreate 返回 Create 会生成的路径，但不建目录、不建文件。
func TestPlanCreate(t *testing.T) {
	now := time.Date(2026, 12, 12, 7, 30, 0, 0, time.UTC)
	dir := filepath.Join(t.TempDir(), "migrations", "default")
	planned, err := PlanCreate(dir, "order", "create_orders", now, "mysql", "_")
	require.NoError(t, err)
	assert.Equal(t, []string{
		filepath.Join(dir, "000001_20261212_create_orders.order.mysql.sql"),
		filepath.Join(dir, "000001_20261212_create_orders.order._.sql"),
	}, planned)
	assert.NoDirExists(t, dir, "nothing is created")

	created, err := Create(dir, "order", "create_orders", now, "mysql", "_")
	require.NoError(t, err)
	assert.Equal(t, planned, created, "Create makes the planned files")
	next, err := PlanCreate(dir, "order", "add_order_note", now)
	require.NoError(t, err)
	assert.Equal(t, []string{filepath.Join(dir, "000002_20261212_add_order_note.order._.sql")}, next)

	_, err = PlanCreate(dir, "order", "Bad", now)
	require.ErrorIs(t, err, ErrInvalidName)
}
