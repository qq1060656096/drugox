package mmigrate

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"time"
)

var (
	// ErrInvalidName 表示模块名、迁移名或驱动名不合法。
	ErrInvalidName = errors.New("mmigrate: invalid name")
	// ErrInvalidMigration 表示迁移目录里的文件不合法：文件名或日期不对、序号重复或不连续、
	// 驱动名未知、StatementBegin/End 标记写错等。
	ErrInvalidMigration = errors.New("mmigrate: invalid migration")
)

// Generic 是迁移文件名里驱动段的特殊值，表示所有数据库通用：<序号>_<日期>_<名字>.<模块>._.sql。
const Generic = "_"

// maxModuleLen 是模块名的最大长度，和记录表 module 列的宽度一致。
const maxModuleLen = 64

// versionDigits 是迁移序号的位数，序号不足 6 位时前面补 0。
// 和 golang-migrate 命令行 migrate create -seq 的默认位数（-digits 6）一致。
const versionDigits = 6

// maxVersion 是最大的迁移序号。
const maxVersion = 999999

// dateLayout 是迁移文件名里日期的格式 YYYYMMDD（UTC）。
const dateLayout = "20060102"

// fileFormat 是迁移文件名的格式说明，用在错误信息里。
const fileFormat = "<6-digit number>_<YYYYMMDD>_<name>.<module>.<driver or _>.sql"

// 迁移文件名各部分的格式。
var (
	// migrationNameRE 是迁移名：只有小写字母、数字、下划线。
	migrationNameRE = regexp.MustCompile(`^[a-z0-9_]+$`)
	// moduleNameRE 是模块名：小写字母开头，只有小写字母、数字、下划线。
	moduleNameRE = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	// driverNameRE 是驱动名：只有小写字母、数字，如 mysql、postgres。
	driverNameRE = regexp.MustCompile(`^[a-z0-9]+$`)
	// migrationFileRE 是迁移文件名 <序号>_<日期>_<名字>.<模块>.<驱动>.sql：序号是 6 位数字，日期是 8 位 YYYYMMDD，
	// 名字只有小写字母、数字、下划线，模块名小写字母开头，驱动段是驱动名或 _。
	migrationFileRE = regexp.MustCompile(`^(\d{6})_(\d{8})_([a-z0-9_]+)\.([a-z][a-z0-9_]*)\.([a-z0-9]+|_)\.sql$`)
)

// File 是从迁移文件名 <序号>_<日期>_<名字>.<模块>.<驱动>.sql 里解析出来的各部分，见 ParseFile。
type File struct {
	// Version 是序号，决定执行顺序，1 到 999999。
	Version int
	// Date 是建文件那天的 UTC 日期 YYYYMMDD，只给人看，不影响执行顺序。
	Date string
	// Name 是迁移名，说明这个迁移做什么，如 add_order_note。
	Name string
	// Module 是这个迁移属于哪个模块，只是标签：不影响执行，不要求模块已注册。
	Module string
	// Driver 是驱动名（gorm 的 Dialector.Name()，如 mysql），所有数据库通用时是 Generic（_）。
	Driver string
}

// ParseFile 解析迁移文件名 name（不带目录），不是合法的迁移文件名（包括日期不存在，如 20261399；
// 模块名超过 64 个字符）时 ok 为 false。驱动名是否认识要到执行时才检查。
func ParseFile(name string) (f File, ok bool) {
	m := migrationFileRE.FindStringSubmatch(name)
	if m == nil || len(m[4]) > maxModuleLen {
		return File{}, false
	}
	if _, err := time.Parse(dateLayout, m[2]); err != nil {
		return File{}, false
	}
	v, err := strconv.Atoi(m[1])
	if err != nil {
		return File{}, false
	}
	return File{Version: v, Date: m[2], Name: m[3], Module: m[4], Driver: m[5]}, true
}

// String 返回 f 的文件名。
func (f File) String() string {
	return fmt.Sprintf("%0*d_%s_%s.%s.%s.sql", versionDigits, f.Version, f.Date, f.Name, f.Module, f.Driver)
}

// label 返回写进记录表 name 列的 <日期>_<名字>。
func (f File) label() string {
	return f.Date + "_" + f.Name
}

// migration 是一个序号的迁移：通用文件和各驱动的文件，日期、名字和模块都相同。
type migration struct {
	version int
	name    string            // <日期>_<名字>，写进记录表
	module  string            // 模块，写进记录表
	files   map[string]string // 驱动名（通用文件是 Generic）→ 文件名
}

// fileFor 返回驱动 driver 要执行的文件：有 .<driver>.sql 用它，否则用通用的 ._.sql，都没有时 ok 为 false。
func (mg migration) fileFor(driver string) (path string, ok bool) {
	if p, ok := mg.files[driver]; ok {
		return p, true
	}
	p, ok := mg.files[Generic]
	return p, ok
}

// group 是迁移目录里一个分组的迁移文件。
type group struct {
	name       string
	fsys       fs.FS       // 分组目录
	migrations []migration // 按序号排列，第 i 个的序号是 i+1
}

// loadGroups 读出迁移目录 fsys 下每个子目录（分组）里的迁移文件，按分组名排序；根目录下的文件（如 embed.go）忽略。
// fsys 为 nil 时返回空列表。
func loadGroups(fsys fs.FS) ([]group, error) {
	if fsys == nil {
		return nil, nil
	}
	entries, err := fs.ReadDir(fsys, ".") // 已按文件名排序
	if err != nil {
		return nil, fmt.Errorf("mmigrate: read migrations: %w", err)
	}
	var groups []group
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sub, err := fs.Sub(fsys, e.Name())
		if err != nil {
			return nil, fmt.Errorf("mmigrate: read migrations: %w", err)
		}
		migrations, err := readMigrations(sub)
		if err != nil {
			return nil, fmt.Errorf("%w: group %s: %w", ErrInvalidMigration, e.Name(), err)
		}
		groups = append(groups, group{name: e.Name(), fsys: sub, migrations: migrations})
	}
	return groups, nil
}

// readMigrations 读出分组目录 fsys 下的迁移文件，按序号合并成 migration。
// 目录下只能有迁移文件，序号从 1 开始连续；同一个序号的文件日期、名字和模块必须相同，日期不检查先后。
// 两个分支各加了同一个序号的迁移，合并后在这里报 duplicate version，改掉后合并的那个的序号即可，日期不用改。
func readMigrations(fsys fs.FS) ([]migration, error) {
	entries, err := fs.ReadDir(fsys, ".") // 已按文件名排序，序号位数固定，同一个序号的文件挨在一起
	if err != nil {
		return nil, err
	}
	var (
		out  []migration
		prev string // 当前序号的第一个文件，用在错误信息里
	)
	for _, e := range entries {
		f, ok := ParseFile(e.Name())
		if !ok || e.IsDir() {
			return nil, fmt.Errorf("unexpected file %s, want %s", e.Name(), fileFormat)
		}
		if f.Version == 0 {
			return nil, fmt.Errorf("invalid version in %s, numbers start at %0*d", e.Name(), versionDigits, 1)
		}
		if n := len(out); n > 0 && out[n-1].version == f.Version {
			mg := &out[n-1]
			if f.label() != mg.name || f.Module != mg.module {
				return nil, fmt.Errorf("duplicate version %0*d: %s and %s", versionDigits, f.Version, prev, e.Name())
			}
			mg.files[f.Driver] = e.Name()
			continue
		}
		if want := len(out) + 1; f.Version != want {
			return nil, fmt.Errorf("missing version %0*d before %s", versionDigits, want, e.Name())
		}
		out = append(out, migration{version: f.Version, name: f.label(), module: f.Module, files: map[string]string{f.Driver: e.Name()}})
		prev = e.Name()
	}
	return out, nil
}
