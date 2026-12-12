package mmigrate

import (
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseFile(t *testing.T) {
	long := strings.Repeat("a", maxModuleLen)
	tests := []struct {
		name string
		want File
		ok   bool
	}{
		{name: "000001_20261210_create_users.user._.sql", want: File{Version: 1, Date: "20261210", Name: "create_users", Module: "user", Driver: "_"}, ok: true},
		{name: "000012_20261210_create_users.user.mysql.sql", want: File{Version: 12, Date: "20261210", Name: "create_users", Module: "user", Driver: "mysql"}, ok: true},
		{name: "999999_20240229_v2_fix.order_item.sqlserver.sql", want: File{Version: 999999, Date: "20240229", Name: "v2_fix", Module: "order_item", Driver: "sqlserver"}, ok: true},
		{name: "000001_20261210_a." + long + "._.sql", want: File{Version: 1, Date: "20261210", Name: "a", Module: long, Driver: "_"}, ok: true},
		// 驱动段是否认识执行时才检查
		{name: "000001_20261210_create_users.user.down.sql", want: File{Version: 1, Date: "20261210", Name: "create_users", Module: "user", Driver: "down"}, ok: true},
		{name: "000001_20261210_a." + long + "a._.sql"},  // 模块名超过 64 个字符
		{name: "000001_20261210_create_users.sql"},       // 旧格式：没有模块段和驱动段
		{name: "000001_20261210_create_users.mysql.sql"}, // 只有一段
		{name: "000001_20261210_create_users.user.sql"},  // 少了驱动段
		{name: "000001_20261210_create_users.user.mysql.up.sql"},
		{name: "000001_20261210_create_users.1user._.sql"},     // 模块名以数字开头
		{name: "000001_20261210_create_users._user._.sql"},     // 模块名以下划线开头
		{name: "000001_20261210_create_users.user.my_sql.sql"}, // 驱动名带下划线
		{name: "000001_20261210_create_users.user.__.sql"},
		{name: "000001_20261210_create_users.User._.sql"},
		{name: "000001_20261399_create_users.user._.sql"}, // 日期不存在
		{name: "000001_create_users.user._.sql"},          // 缺少日期
		{name: "00001_20261210_create_users.user._.sql"},  // 序号不是 6 位
		{name: "000001_20261210_CreateUsers.user._.sql"},
		{name: "000001_20261210_create_users.user.MySQL.sql"},
		{name: "000001_20261210_create_users.user._.sql.bak"},
		{name: "000001_20261210_.user._.sql"},
		{name: "README.md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseFile(tt.name)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
			if ok {
				assert.Equal(t, tt.name, got.String(), "String is the inverse of ParseFile")
			}
		})
	}
}

func TestLoadGroups(t *testing.T) {
	file := &fstest.MapFile{Data: []byte("SELECT 1;")}
	tests := []struct {
		name       string
		fsys       fs.FS
		wantGroups []string
		wantFiles  map[string][]string // 分组 → 各序号的文件名，按序号、驱动名
		wantErr    error
		wantMsg    string
	}{
		{
			name: "groups sorted",
			fsys: fstest.MapFS{
				"default/000002_20261210_add_order_settings_note.order._.sql":      file,
				"default/000001_20261210_create_order_settings.order.mysql.sql":    file,
				"default/000001_20261210_create_order_settings.order.postgres.sql": file,
				"business/000001_20261210_create_orders.order._.sql":               file,
			},
			wantGroups: []string{"business", "default"},
			wantFiles: map[string][]string{
				"business": {"000001_20261210_create_orders.order._.sql"},
				"default": {
					"000001_20261210_create_order_settings.order.mysql.sql",
					"000001_20261210_create_order_settings.order.postgres.sql",
					"000002_20261210_add_order_settings_note.order._.sql",
				},
			},
		},
		{
			// migrations 目录里的 embed.go 不是迁移文件
			name:       "files in root are ignored",
			fsys:       fstest.MapFS{"embed.go": file, "tenant/000001_20261210_a.user._.sql": file, "default/000001_20261210_a.user._.sql": file},
			wantGroups: []string{"default", "tenant"},
		},
		{name: "empty group", fsys: fstest.MapFS{"default": {Mode: fs.ModeDir}}, wantGroups: []string{"default"}},
		{name: "no subdirectories", fsys: fstest.MapFS{"embed.go": file}},
		{name: "empty", fsys: fstest.MapFS{}},
		{name: "nil fs"},
		{name: "missing directory", fsys: os.DirFS("testdata/missing"), wantErr: fs.ErrNotExist, wantMsg: "mmigrate: read migrations: "},
		{
			name:    "invalid file",
			fsys:    fstest.MapFS{"default/000001_20261210_a.user._.sql": file, "tenant/README.md": file},
			wantErr: ErrInvalidMigration,
			wantMsg: "mmigrate: invalid migration: group tenant: unexpected file README.md",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			groups, err := loadGroups(tt.fsys)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.ErrorContains(t, err, tt.wantMsg)
				assert.Nil(t, groups)
				return
			}
			require.NoError(t, err)

			var names []string
			for _, g := range groups {
				names = append(names, g.name)
				if want, ok := tt.wantFiles[g.name]; ok {
					var files []string
					for _, mg := range g.migrations {
						for _, d := range []string{"mysql", "postgres", Generic} {
							if f, ok := mg.files[d]; ok {
								files = append(files, f)
							}
						}
					}
					assert.Equal(t, want, files)
				}
			}
			assert.Equal(t, tt.wantGroups, names)
		})
	}
}

func TestReadMigrations(t *testing.T) {
	empty := &fstest.MapFile{}
	tests := []struct {
		name    string
		files   []string
		want    []migration
		wantErr string
	}{
		{name: "empty"},
		{
			name:  "generic and driver files",
			files: []string{"000001_20261210_a.user.mysql.sql", "000001_20261210_a.user._.sql", "000001_20261210_a.user.postgres.sql", "000002_20261211_b.order._.sql"},
			want: []migration{
				{version: 1, name: "20261210_a", module: "user", files: map[string]string{
					"_": "000001_20261210_a.user._.sql", "mysql": "000001_20261210_a.user.mysql.sql", "postgres": "000001_20261210_a.user.postgres.sql",
				}},
				{version: 2, name: "20261211_b", module: "order", files: map[string]string{"_": "000002_20261211_b.order._.sql"}},
			},
		},
		{
			name:  "driver files only",
			files: []string{"000001_20261210_a.user.mysql.sql"},
			want:  []migration{{version: 1, name: "20261210_a", module: "user", files: map[string]string{"mysql": "000001_20261210_a.user.mysql.sql"}}},
		},
		{
			// 两个分支各加了 000002
			name:    "duplicate version",
			files:   []string{"000001_20261210_a.user._.sql", "000002_20261211_b.user._.sql", "000002_20261212_c.order._.sql"},
			wantErr: "duplicate version 000002: 000002_20261211_b.user._.sql and 000002_20261212_c.order._.sql",
		},
		{
			name:    "driver file with another name",
			files:   []string{"000001_20261210_a.user.mysql.sql", "000001_20261210_b.user.postgres.sql"},
			wantErr: "duplicate version 000001: 000001_20261210_a.user.mysql.sql and 000001_20261210_b.user.postgres.sql",
		},
		{
			name:    "driver file with another date",
			files:   []string{"000001_20261210_a.user._.sql", "000001_20261211_a.user.mysql.sql"},
			wantErr: "duplicate version 000001: 000001_20261210_a.user._.sql and 000001_20261211_a.user.mysql.sql",
		},
		{
			name:    "driver file with another module",
			files:   []string{"000001_20261210_a.order.mysql.sql", "000001_20261210_a.user.postgres.sql"},
			wantErr: "duplicate version 000001: 000001_20261210_a.order.mysql.sql and 000001_20261210_a.user.postgres.sql",
		},
		{name: "missing version", files: []string{"000001_20261210_a.user._.sql", "000003_20261210_c.user._.sql"}, wantErr: "missing version 000002 before 000003_20261210_c.user._.sql"},
		{name: "not starting at one", files: []string{"000002_20261210_b.user._.sql"}, wantErr: "missing version 000001 before 000002_20261210_b.user._.sql"},
		{name: "version zero", files: []string{"000000_20261210_a.user._.sql"}, wantErr: "invalid version in 000000_20261210_a.user._.sql, numbers start at 000001"},
		{
			name:    "unexpected file",
			files:   []string{"000001_20261210_a.user._.sql", "README.md"},
			wantErr: "unexpected file README.md, want <6-digit number>_<YYYYMMDD>_<name>.<module>.<driver or _>.sql",
		},
		{name: "subdirectory", files: []string{"000001_20261210_a.user._.sql/x"}, wantErr: "unexpected file 000001_20261210_a.user._.sql"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := fstest.MapFS{}
			for _, f := range tt.files {
				fsys[f] = empty
			}
			got, err := readMigrations(fsys)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestFileFor(t *testing.T) {
	mg := migration{files: map[string]string{"_": "a._.sql", "mysql": "a.mysql.sql"}}
	tests := []struct {
		driver string
		want   string
	}{
		{driver: "mysql", want: "a.mysql.sql"},
		{driver: "postgres", want: "a._.sql"},
	}
	for _, tt := range tests {
		t.Run(tt.driver, func(t *testing.T) {
			got, ok := mg.fileFor(tt.driver)
			assert.True(t, ok)
			assert.Equal(t, tt.want, got)
		})
	}

	// 没有通用文件时只有写了文件的驱动能用
	delete(mg.files, Generic)
	_, ok := mg.fileFor("postgres")
	assert.False(t, ok)
}
