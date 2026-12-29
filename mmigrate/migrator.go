package mmigrate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/qq1060656096/drugox/mdb"
)

// builtinDrivers 是内置认识的驱动名，和 gorm 各驱动的 Dialector.Name()、mdb 各驱动包的 Name 相同。
// 迁移文件名里的驱动段必须是其中之一、配置里某个连接的方言，或者 Generic（_）。
var builtinDrivers = []string{"mysql", "oracle", "postgres", "sqlite", "sqlserver"}

// ErrUnsupportedDriver 表示某个目标库的数据库不支持：某个序号既没有这种数据库的 .<驱动>.sql，也没有通用的 ._.sql。
var ErrUnsupportedDriver = errors.New("mmigrate: unsupported driver")

// ErrNoTarget 表示 Filter 给了条件，配置里却一个目标库都没选中，多半是分组、连接或库名写错了，
// 也可能是分组没有配置。选中的目标库没有迁移要处理（如分组还没有迁移文件）不算错误。
var ErrNoTarget = errors.New("mmigrate: no target database matches")

// Filter 选出要处理的目标库，字段为空表示不按这个字段过滤。
// 有字段不为空、配置里却一个目标库都没选中时，Up 和 Status 返回 ErrNoTarget。
type Filter struct {
	// Group 是分组名。
	Group string
	// Conn 是连接名。
	Conn string
	// Database 是库名，只匹配 Database 等于它的目标（登记了库的连接上的库）。
	Database string
}

// describe 返回 f 里不为空的条件，如 group "tenant", conn "tenant_1"。
func (f Filter) describe() string {
	var parts []string
	for _, c := range []struct{ name, value string }{{"group", f.Group}, {"conn", f.Conn}, {"database", f.Database}} {
		if c.value != "" {
			parts = append(parts, fmt.Sprintf("%s %q", c.name, c.value))
		}
	}
	return strings.Join(parts, ", ")
}

// Option 是 New 的可选参数。
type Option func(*options)

// Target 是一个迁移目标。Database 为空时直接使用连接指定的库。
type Target Filter

type options struct {
	databases   map[[2]string][]string
	unavailable map[[2]string]unavailable
	logger      *slog.Logger
}

// unavailable 是一个没打开的连接。
type unavailable struct {
	driver string
	err    error
}

// WithDatabases 将共享连接的迁移目标限定为列出的库，忽略空名，按库名排序并去重。
// 只传入项目已授权的库名。未设置时迁移连接自身的库。
func WithDatabases(group, conn string, names ...string) Option {
	names = slices.Clone(names)
	slices.Sort(names)
	names = slices.DeleteFunc(slices.Compact(names), func(name string) bool { return name == "" })
	return func(o *options) {
		if o.databases == nil {
			o.databases = make(map[[2]string][]string)
		}
		o.databases[[2]string{group, conn}] = names
	}
}

// WithUnavailable 登记一个没有打开的连接，它不在 New 的 db 里，但仍然是迁移目标。driver 是它的方言，err 是没打开的原因，
// 不能为 nil。Status 照样列出它，err 包装在 Status.Err 里；Filter 选中它时 Up 返回 err，一个库都不动。
func WithUnavailable(group, conn, driver string, err error) Option {
	return func(o *options) {
		if o.unavailable == nil {
			o.unavailable = make(map[[2]string]unavailable)
		}
		o.unavailable[[2]string{group, conn}] = unavailable{driver: driver, err: err}
	}
}

// WithLogger 设置日志输出到的 logger：每执行完一个迁移记一条 info，
// 跳过没有配置的分组、数据库比代码新时记一条 warn。不设置或 l 为 nil 时用 slog.Default()。
func WithLogger(l *slog.Logger) Option {
	return func(o *options) {
		o.logger = l
	}
}

// targetCatalog 提供规划迁移所需的目标库操作。
type targetCatalog interface {
	Groups() []string
	Conns(string) ([]string, error)
	Conn(string, string) (*mdb.Connection, error)
}

// Migrator 按分组在 database 配置的目标库上执行迁移。不加锁，同一个库不要同时 Up。
type Migrator struct {
	databases   map[[2]string][]string
	unavailable map[[2]string]unavailable
	catalog     targetCatalog
	fsys        fs.FS
	logger      *slog.Logger
}

// New 创建 Migrator。db 不能为 nil；fsys 是迁移目录，每个子目录是一个分组，放这个分组的迁移文件，
// 根目录下的文件忽略；为 nil 时没有迁移。fsys 在每次操作开始时读取和检查，不合法时操作返回 ErrInvalidMigration。
func New(db *mdb.Manager, fsys fs.FS, opts ...Option) *Migrator {
	o := options{}
	for _, opt := range opts {
		opt(&o)
	}
	if o.logger == nil {
		o.logger = slog.Default()
	}
	return &Migrator{databases: o.databases, unavailable: o.unavailable, catalog: db, fsys: fsys, logger: o.logger}
}

// step 是一个迁移在某种数据库上要执行的内容。
type step struct {
	version int
	name    string // <日期>_<名字>，写进记录表
	module  string // 模块，写进记录表
	file    string // 文件名
	script
}

// task 是一个目标库和要在它上面执行的迁移。
type task struct {
	target Target
	driver string // 目标库的方言，即 gorm 的 Dialector.Name()
	steps  []step // 第 i 个的序号是 i+1
	err    error  // 连接没打开的原因，打开了时是 nil
}

// String 返回 <方言> <分组>.<连接>[.<库>]，用于错误信息。
func (t task) String() string {
	s := t.driver + " " + t.target.Group + "." + t.target.Conn
	if t.target.Database != "" {
		s += "." + t.target.Database
	}
	return s
}

// groups 按名称列出有连接的分组，包括连接都没打开的。
func (m *Migrator) groups() []string {
	groups := m.catalog.Groups()
	for k := range m.unavailable {
		groups = append(groups, k[0])
	}
	slices.Sort(groups)
	return slices.Compact(groups)
}

// conns 按名称列出分组的连接，包括没打开的。
func (m *Migrator) conns(group string) ([]string, error) {
	conns, err := m.catalog.Conns(group)
	opened := err == nil
	if err != nil && !errors.Is(err, mdb.ErrGroupNotFound) {
		return nil, err
	}
	for k := range m.unavailable {
		if k[0] == group {
			conns = append(conns, k[1])
		}
	}
	if !opened && len(conns) == 0 {
		return nil, err
	}
	slices.Sort(conns)
	return slices.Compact(conns), nil
}

// dialect 返回连接的方言。连接没打开时 reason 是原因。
func (m *Migrator) dialect(group, conn string) (driver string, reason, err error) {
	if u, ok := m.unavailable[[2]string{group, conn}]; ok {
		return u.driver, u.err, nil
	}
	c, err := m.catalog.Conn(group, conn)
	if err != nil {
		return "", nil, fmt.Errorf("mmigrate: %w", err)
	}
	return c.DB().Dialector.Name(), nil, nil
}

func (m *Migrator) targets(group string) ([]Target, error) {
	conns, err := m.conns(group)
	if err != nil {
		return nil, err
	}
	var targets []Target
	for _, conn := range conns {
		names, shared := m.databases[[2]string{group, conn}]
		if !shared {
			targets = append(targets, Target{Group: group, Conn: conn})
			continue
		}
		for _, name := range names {
			targets = append(targets, Target{Group: group, Conn: conn, Database: name})
		}
	}
	return targets, nil
}

// plan 计算要处理的目标库：按分组名排序，每个分组列出连接，每个目标配上这个分组的迁移，再按 f 过滤。
// 配置里没有的分组跳过并记一条 warn，不报错。f 有条件、配置里却一个目标库都没选中时返回 ErrNoTarget。
//
// 还没连数据库就检查完所有选中分组的迁移：文件名里的驱动名是否认识（ErrInvalidMigration），
// 每个目标库的方言在每个序号下是否都有文件（ErrUnsupportedDriver），文件能否拆成语句（ErrInvalidMigration）。
// 有问题时返回错误，一个库都不动。
func (m *Migrator) plan(ctx context.Context, f Filter) ([]task, error) {
	groups, err := loadGroups(m.fsys)
	if err != nil {
		return nil, err
	}
	groups = slices.DeleteFunc(groups, func(g group) bool { return !match(f.Group, g.name) })
	if err := m.checkDrivers(groups); err != nil {
		return nil, err
	}

	type key struct {
		group  string
		driver string
	}
	cache := make(map[key][]step) // 同一个分组在同一种数据库上的文件只读一次
	var tasks []task
	for _, g := range groups {
		targets, err := m.targets(g.name)
		if errors.Is(err, mdb.ErrGroupNotFound) {
			m.logger.WarnContext(ctx, "mmigrate skipped: group not configured", "group", g.name)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("mmigrate: targets of group %s: %w", g.name, err)
		}
		for _, t := range targets {
			if !match(f.Conn, t.Conn) || !match(f.Database, t.Database) {
				continue
			}
			driver, reason, err := m.dialect(t.Group, t.Conn)
			if err != nil {
				return nil, err
			}
			tk := task{target: t, driver: driver, err: reason}
			k := key{g.name, tk.driver}
			steps, ok := cache[k]
			if !ok {
				if steps, err = newSteps(g, tk.driver); err != nil {
					return nil, fmt.Errorf("%w (target %s)", err, tk)
				}
				cache[k] = steps
			}
			tk.steps = steps
			tasks = append(tasks, tk)
		}
	}
	if len(tasks) == 0 && f != (Filter{}) {
		found, err := m.anyTarget(f)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, fmt.Errorf("%w %s", ErrNoTarget, f.describe())
		}
	}
	return tasks, nil
}

// anyTarget 报告配置里有没有 f 选中的目标库，不管它的分组有没有迁移文件。
func (m *Migrator) anyTarget(f Filter) (bool, error) {
	for _, g := range m.groups() {
		if !match(f.Group, g) {
			continue
		}
		targets, err := m.targets(g)
		if err != nil {
			return false, fmt.Errorf("mmigrate: targets of group %s: %w", g, err)
		}
		for _, t := range targets {
			if match(f.Conn, t.Conn) && match(f.Database, t.Database) {
				return true, nil
			}
		}
	}
	return false, nil
}

// checkDrivers 检查迁移文件名里的驱动名都认识：内置的驱动名，或者配置里某个连接的方言。
// 用来发现 .postgresql.sql 这类写错的文件名，否则它们会被静默忽略。
func (m *Migrator) checkDrivers(groups []group) error {
	var dialects []string
	for _, g := range m.groups() {
		conns, err := m.conns(g)
		if err != nil {
			return fmt.Errorf("mmigrate: %w", err)
		}
		for _, c := range conns {
			driver, _, err := m.dialect(g, c)
			if err != nil {
				return err
			}
			dialects = append(dialects, driver)
		}
	}
	return checkDriverNames(groups, dialects)
}

// checkDriverNames 检查 groups 里迁移文件名的驱动名都是 Generic、内置的驱动名或 dialects 里的方言。
func checkDriverNames(groups []group, dialects []string) error {
	known := map[string]bool{Generic: true}
	for _, d := range slices.Concat(builtinDrivers, dialects) {
		known[d] = true
	}
	for _, g := range groups {
		for _, mg := range g.migrations {
			for _, d := range slices.Sorted(maps.Keys(mg.files)) {
				if !known[d] {
					return fmt.Errorf("%w: group %s: unknown driver %q in %s, want one of %v, %s or a configured dialect",
						ErrInvalidMigration, g.name, d, mg.files[d], builtinDrivers, Generic)
				}
			}
		}
	}
	return nil
}

// Check 不连数据库检查迁移目录 fsys（和 New 的 fsys 一样，每个子目录是一个分组）：文件名、序号连续、
// 同一个序号的文件、驱动名（Generic、内置的驱动名或 dialects 里的方言），以及每个文件能否拆成语句。
// 有问题时返回 ErrInvalidMigration。适合写进单元测试，提交前发现问题；配置里用了自定义方言时把方言名传进 dialects。
//
// 不检查每种数据库在每个序号下是否都有文件，这取决于配置里有哪些目标库，Up、Status 时才检查（ErrUnsupportedDriver）。
func Check(fsys fs.FS, dialects ...string) error {
	groups, err := loadGroups(fsys)
	if err != nil {
		return err
	}
	if err := checkDriverNames(groups, dialects); err != nil {
		return err
	}
	for _, g := range groups {
		for _, mg := range g.migrations {
			for _, d := range slices.Sorted(maps.Keys(mg.files)) {
				data, err := fs.ReadFile(g.fsys, mg.files[d])
				if err != nil {
					return fmt.Errorf("mmigrate: group %s: %w", g.name, err)
				}
				if _, err := parseSQL(string(data)); err != nil {
					return fmt.Errorf("%w: group %s: %s: %w", ErrInvalidMigration, g.name, mg.files[d], err)
				}
			}
		}
	}
	return nil
}

// newSteps 取出分组 g 在方言 driver 上每个序号要执行的文件，读出并拆成语句。
func newSteps(g group, driver string) ([]step, error) {
	steps := make([]step, 0, len(g.migrations))
	for _, mg := range g.migrations {
		path, ok := mg.fileFor(driver)
		if !ok {
			return nil, fmt.Errorf("%w: group %s: version %0*d has neither .%s.sql nor .%s.sql",
				ErrUnsupportedDriver, g.name, versionDigits, mg.version, driver, Generic)
		}
		data, err := fs.ReadFile(g.fsys, path)
		if err != nil {
			return nil, fmt.Errorf("mmigrate: group %s: %w", g.name, err)
		}
		sc, err := parseSQL(string(data))
		if err != nil {
			return nil, fmt.Errorf("%w: group %s: %s: %w", ErrInvalidMigration, g.name, path, err)
		}
		steps = append(steps, step{version: mg.version, name: mg.name, module: mg.module, file: path, script: sc})
	}
	return steps, nil
}

// match 判断 value 是否满足过滤条件 want，want 为空表示不过滤。
func match(want, value string) bool {
	return want == "" || want == value
}
