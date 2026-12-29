package mmigrate

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"
)

// transactional 是 DDL 能放进事务的方言：每个迁移文件和它的记录在一个事务里执行，失败时整个回滚。
// MySQL、Oracle 的 DDL 会自动提交，不在其中；不认识的方言也不用事务。
var transactional = map[string]bool{"postgres": true, "sqlite": true, "sqlserver": true}

// Status 是一个目标库的迁移状态。
type Status struct {
	// Target 是目标库。
	Target Target
	// Driver 是目标库的方言，即选迁移文件用的驱动名，如 mysql。
	Driver string
	// Version 是 Target 的分组已经执行到的序号，即记录表里这个分组最大的序号，0 表示还没执行过。
	Version int
	// Latest 是迁移文件里最大的序号。Version 比它大表示数据库比代码新（如滚动发布时的旧实例）。
	Latest int
	// Pending 是还没执行的序号，升序。
	Pending []int
	// PendingFiles 是 Pending 里每个序号在 Driver 上要执行的迁移文件名，和 Pending 一一对应。
	PendingFiles []string
	// Mismatch 是执行过的迁移和现在的文件对不上的第一处，包装 ErrMismatch；早先的记录表里有没搬过来的记录时
	// 包装 ErrLegacyRecords；都对得上时是 nil。
	// 不为 nil 时 Up 在这个库上报同一个错误，Pending 里的一个都不会执行。
	Mismatch error
	// Err 是读不到这个库的状态的原因，如连不上（见 WithUnavailable）、没有权限；这时 Version 是 0，Pending、PendingFiles、
	// Mismatch 都是空的。
	Err error
}

// Up 在 f 选中的每个目标库上执行序号比已执行到的序号大的迁移；已经是最新版本不算错误。
// 迁移只能往前，没有回退：要撤销某个改动，新增一个迁移。
//
// ctx 取消后不再开始新的迁移，正在执行的那个照常执行完、记进记录表，然后返回 ctx 的错误；所以 ctx 的超时不会打断卡住的
// 语句，要限制语句的时间用 DSN 或数据库的设置。还没开始执行迁移时（取连接、建记录表、读记录）立即取消。
//
// 不加锁：多个进程同时 Up 同一个库会互相冲突，只从一个地方执行迁移，如部署时单独跑一次。
// 出错就停下并返回错误，不再处理后面的迁移和目标库；已执行完的迁移都已记进记录表，
// 修好后重新 Up 会从失败的那个迁移接着执行。某个库执行过的迁移和现在的文件对不上时返回 ErrMismatch，
// 早先的记录表里有没搬过来的记录时返回 ErrLegacyRecords，这个库不动。
// f 选中的库里有没打开的连接（见 WithUnavailable）时，返回它们的错误，一个库都不动。
func (m *Migrator) Up(ctx context.Context, f Filter) error {
	tasks, err := m.plan(ctx, f)
	if err != nil {
		return err
	}
	var errs []error
	for _, tk := range tasks {
		if tk.err != nil {
			errs = append(errs, fmt.Errorf("mmigrate: up %s: %w", tk, tk.err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	for _, tk := range tasks {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("mmigrate: up: %w", err)
		}
		if err := m.up(ctx, tk); err != nil {
			return err
		}
	}
	return nil
}

// Status 返回 f 选中的每个目标库的迁移状态，顺序和执行顺序一致。
// 只读；记录表不存在时当作所有迁移都还没执行，不建表。某个库的状态读不到时原因放在它的 Err 里，接着读下一个；
// 返回的错误只来自迁移文件、f 和 ctx。
func (m *Migrator) Status(ctx context.Context, f Filter) ([]Status, error) {
	tasks, err := m.plan(ctx, f)
	if err != nil {
		return nil, err
	}
	out := make([]Status, 0, len(tasks))
	for _, tk := range tasks {
		var rows []historyRow
		var legacy error
		err := tk.err
		if err == nil {
			err = m.pin(ctx, tk.target, func(tx *gorm.DB) error {
				if legacy = checkLegacy(tx, tk.driver); legacy != nil && !errors.Is(legacy, ErrLegacyRecords) {
					return legacy
				}
				var err error
				rows, err = appliedRows(tx, tk.driver, tk.target.Group)
				return err
			})
		}
		if err != nil {
			err = fmt.Errorf("mmigrate: status %s: %w", tk, err)
			if ctx.Err() != nil {
				return nil, err
			}
			out = append(out, Status{Target: tk.target, Driver: tk.driver, Latest: len(tk.steps), Err: err})
			continue
		}
		version := appliedVersion(rows)
		st := Status{Target: tk.target, Driver: tk.driver, Version: version, Latest: len(tk.steps)}
		if err := cmp.Or(legacy, checkApplied(rows, tk.steps)); err != nil {
			st.Mismatch = fmt.Errorf("mmigrate: %s: %w", tk, err)
		}
		for _, s := range tk.steps[min(version, len(tk.steps)):] {
			st.Pending = append(st.Pending, s.version)
			st.PendingFiles = append(st.PendingFiles, s.file)
		}
		out = append(out, st)
	}
	return out, nil
}

// up 在一个目标库上建记录表，再按序号执行还没执行的迁移。没有要执行的迁移时记一条 info 日志，
// 重复执行时也能看出每个库都已经是最新的。
func (m *Migrator) up(ctx context.Context, tk task) error {
	return m.pin(ctx, tk.target, func(tx *gorm.DB) error {
		t := tk.target
		imported, err := ensureHistory(tx, tk.driver, t.Group)
		if err != nil {
			return fmt.Errorf("mmigrate: prepare %s on %s: %w", historyTable, tk, err)
		}
		if imported > 0 {
			m.logger.InfoContext(ctx, "mmigrate imported the records of "+legacyTable,
				"group", t.Group, "conn", t.Conn, "database", t.Database, "count", imported)
		}
		if err := checkLegacy(tx, tk.driver); err != nil {
			return fmt.Errorf("mmigrate: up %s: %w", tk, err)
		}
		rows, err := appliedRows(tx, tk.driver, t.Group)
		if err != nil {
			return fmt.Errorf("mmigrate: up %s: %w", tk, err)
		}
		if err := checkApplied(rows, tk.steps); err != nil {
			return fmt.Errorf("mmigrate: up %s: %w", tk, err)
		}
		version := appliedVersion(rows)
		if version > len(tk.steps) {
			m.logger.WarnContext(ctx, "mmigrate skipped: database is ahead of files",
				"group", t.Group, "conn", t.Conn, "database", t.Database, "version", version, "latest", len(tk.steps))
			return nil
		}
		if version == len(tk.steps) {
			m.logger.InfoContext(ctx, "mmigrate up to date",
				"group", t.Group, "conn", t.Conn, "database", t.Database, "version", version)
			return nil
		}
		for _, s := range tk.steps[version:] {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("mmigrate: up %s: %w", tk, err)
			}
			start := time.Now()
			if err := m.applyWhole(ctx, tx, tk, s); err != nil {
				return fmt.Errorf("mmigrate: up %s version %0*d (%s): %w", tk, versionDigits, s.version, s.file, err)
			}
			m.logger.InfoContext(ctx, "mmigrate applied",
				"group", t.Group, "conn", t.Conn, "database", t.Database, "version", s.version, "module", s.module,
				"file", s.file, "duration", time.Since(start))
		}
		return nil
	})
}

// applyWhole 执行一个迁移并插入记录，中途 ctx 取消也做完：MySQL、Oracle 上打断到一半的迁移已经生效、却没有记录，
// 重新执行会重复。这时记一条 warn，让人知道还在等哪个迁移，由 up 在下一个迁移之前停下。
func (m *Migrator) applyWhole(ctx context.Context, tx *gorm.DB, tk task, s step) error {
	logged := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(logged)
		m.logger.WarnContext(ctx, "mmigrate stopping: waiting for the running migration",
			"group", tk.target.Group, "conn", tk.target.Conn, "database", tk.target.Database, "version", s.version, "file", s.file)
	})
	err := apply(tx.WithContext(context.WithoutCancel(ctx)), transactional[tk.driver] && !s.noTransaction, tk.target.Group, s)
	if !stop() {
		<-logged
	}
	return err
}

// apply 逐条执行分组 group 的迁移 s 的语句，再插入记录。inTx 为 true 时把这些放在一个事务里，失败时整个回滚；
// 否则（MySQL、Oracle 或文件写了 NoTransaction）失败时前面执行过的语句已经生效，记录不插入。
func apply(tx *gorm.DB, inTx bool, group string, s step) error {
	run := func(tx *gorm.DB) error {
		stmts := withMigrationArgs(tx)
		for i, stmt := range s.statements {
			if err := stmts.Exec(stmt).Error; err != nil {
				return fmt.Errorf("statement %d: %w", i+1, err)
			}
		}
		if err := record(tx, group, s); err != nil {
			return fmt.Errorf("record in %s: %w", historyTable, err)
		}
		return nil
	}
	if inTx {
		return tx.Transaction(run)
	}
	return run(tx)
}

// argsDialector 由要在迁移语句上多带驱动选项的方言实现，见 mdb/oracle：Oracle 上编译失败的存储过程、触发器只有带上选项
// 才报错。放在接口里，本包就不用依赖要 cgo 的驱动。
type argsDialector interface {
	MigrationArgs() []any
}

// withMigrationArgs 返回执行迁移语句用的会话：方言实现了 argsDialector 时，每条语句都多带它的参数，tx 本身不变。
// 不能用 Exec 的参数传：GORM 会拿它替换语句里的 ? 和 @。
func withMigrationArgs(tx *gorm.DB) *gorm.DB {
	d, ok := tx.Dialector.(argsDialector)
	if !ok {
		return tx
	}
	stmts := tx.Session(&gorm.Session{NewDB: true, Context: tx.Statement.Context})
	stmts.Statement.ConnPool = argsPool{ConnPool: tx.Statement.ConnPool, args: d.MigrationArgs()}
	return stmts
}

// argsPool 在 ConnPool 的每次执行后面多带 args。
type argsPool struct {
	gorm.ConnPool
	args []any
}

// ExecContext 执行 query，参数是 args 后面加上 p.args。
func (p argsPool) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return p.ConnPool.ExecContext(ctx, query, slices.Concat(args, p.args)...)
}

// pin 为独立库和共享库借用固定连接，一个文件里的语句都在同一会话上执行。
func (m *Migrator) pin(ctx context.Context, t Target, fn func(tx *gorm.DB) error) error {
	c, err := m.catalog.Conn(t.Group, t.Conn)
	if err != nil {
		return fmt.Errorf("mmigrate: %w", err)
	}
	return c.DB().WithContext(ctx).Connection(func(pinned *gorm.DB) error {
		if t.Database != "" {
			db, err := c.Use(pinned, t.Database)
			if err != nil {
				return err
			}
			return fn(db)
		}
		// 默认写事务结束时 GORM 从 Config 恢复连接，不能退回原池。
		db := pinned.Session(&gorm.Session{NewDB: true, Context: ctx})
		db.Config.ConnPool = pinned.Statement.ConnPool
		return fn(db)
	})
}
