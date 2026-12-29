package mmigrate

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ErrMismatch 表示某个目标库上执行过的迁移和现在的文件对不上：同一个序号换成了别的迁移，或者文件里的语句改过。
// 执行过的迁移不会再执行，照常往下走的话，改动会悄悄丢掉，所以 Up 遇到它就停下，这个库一个迁移都不执行。
var ErrMismatch = errors.New("mmigrate: applied migration does not match its file")

// ErrLegacyRecords 表示早先的记录表 mmigrate_history 里有 mmigrate_applied 没有的记录：升级后又退回早先的版本执行过迁移。
// 照常往下走会把它们再执行一遍，所以 Up 遇到它就停下，这个库一个迁移都不执行。
var ErrLegacyRecords = errors.New("mmigrate: " + legacyTable + " has records missing from " + historyTable)

// historyTable 是记录表名，每个目标库一张，几个分组的目标是同一个库时共用。
const historyTable = "mmigrate_applied"

// legacyTable 是早先的记录表名：那张表不分组，一个库只能有一个分组的迁移。只在 importLegacy、
// checkLegacy 和 appliedRows 里读，不再写。
const legacyTable = "mmigrate_history"

// historyRow 是记录表的一行：一个分组执行完的一个迁移。只插入，不更新。
type historyRow struct {
	// Group 是迁移所在的分组。每个分组一条序号线：两个分组的目标是同一个库时（如业务库和队列库配成同一个），
	// 各看各的记录。列名不叫 group：它在 SQL 里是保留字。
	Group string `gorm:"column:group_name;primaryKey;size:128"`
	// Version 是迁移序号，一个分组里不重复。
	Version int `gorm:"primaryKey;autoIncrement:false"`
	// Module 是迁移文件名里的模块，用来核对这个序号还是不是同一个迁移。
	Module string `gorm:"size:64;not null"`
	// Name 是迁移文件名里的 <日期>_<名字>，用来核对这个序号还是不是同一个迁移。
	Name string `gorm:"size:255;not null"`
	// Checksum 是执行过的语句的校验值，见 script.checksum。为空时不核对内容。
	Checksum string `gorm:"size:64"`
	// AppliedAt 是执行完的时间（UTC），只写不读：MySQL 的 DSN 没开 parseTime 时读不出 time.Time。
	AppliedAt time.Time `gorm:"->:false;<-:create;not null"`
}

// TableName 返回记录表名。
func (historyRow) TableName() string { return historyTable }

// hasTable 判断方言为 driver 的当前库里有没有表 table。
// 只看当前 schema：gorm-oracle 的 HasTable 只查登录用户的表，Use 切到别的 schema 后就不对了；gorm 的 sqlserver 驱动
// 查所有 schema，会把别的 schema 里的记录表当成自己的，所以这两种自己查。
func hasTable(tx *gorm.DB, driver, table string) (bool, error) {
	var query string
	switch driver {
	case "oracle":
		// mdb 的 Oracle 驱动不给名字加引号，表名存成大写
		query = "SELECT COUNT(*) FROM ALL_TABLES WHERE OWNER = SYS_CONTEXT('USERENV', 'CURRENT_SCHEMA') AND TABLE_NAME = '" + strings.ToUpper(table) + "'"
	case "sqlserver":
		query = "SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = SCHEMA_NAME() AND TABLE_NAME = '" + table + "'"
	default:
		return tx.Migrator().HasTable(table), nil
	}
	var n int64
	err := tx.Raw(query).Row().Scan(&n)
	return n > 0, err
}

// hasChecksum 判断方言为 driver 的当前库的记录表有没有 checksum 列：早先建的没有。Oracle、SQL Server 要自己查的原因见 hasTable。
func hasChecksum(tx *gorm.DB, driver string) (bool, error) {
	var query string
	switch driver {
	case "oracle":
		query = "SELECT COUNT(*) FROM ALL_TAB_COLUMNS WHERE OWNER = SYS_CONTEXT('USERENV', 'CURRENT_SCHEMA') AND TABLE_NAME = '" +
			strings.ToUpper(historyTable) + "' AND COLUMN_NAME = 'CHECKSUM'"
	case "sqlserver":
		query = "SELECT COUNT(*) FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA = SCHEMA_NAME() AND TABLE_NAME = '" + historyTable + "' AND COLUMN_NAME = 'checksum'"
	default:
		return tx.Migrator().HasColumn(&historyRow{}, "checksum"), nil
	}
	var n int64
	err := tx.Raw(query).Row().Scan(&n)
	return n > 0, err
}

// ensureHistory 在当前库里没有记录表时建表，表结构由 gorm 按方言生成，早先建的表缺 checksum 列时加上；
// 再把早先的记录表里的记录搬过来（importLegacy），返回搬了几条。
func ensureHistory(tx *gorm.DB, driver, group string) (imported int64, err error) {
	ok, err := hasTable(tx, driver, historyTable)
	if err != nil {
		return 0, err
	}
	if !ok {
		if err := checkSchema(tx, driver); err != nil {
			return 0, err
		}
		if err := tx.Migrator().CreateTable(&historyRow{}); err != nil {
			return 0, err
		}
	} else if ok, err := hasChecksum(tx, driver); err != nil {
		return 0, err
	} else if !ok {
		if err := tx.Migrator().AddColumn(&historyRow{}, "Checksum"); err != nil {
			return 0, err
		}
	}
	return importLegacy(tx, driver, group)
}

// checkSchema 在 PostgreSQL 上检查有没有能建表的 schema：search_path 指向不存在的 schema 时连接照样成功，建表才报错，
// 而且错误里没有 schema 名。其他数据库的库不存在时连不上，不用检查。
func checkSchema(tx *gorm.DB, driver string) error {
	if driver != "postgres" {
		return nil
	}
	var missing bool
	var path string
	if err := tx.Raw("SELECT current_schema() IS NULL, current_setting('search_path')").Row().Scan(&missing, &path); err != nil || !missing {
		return err
	}
	return fmt.Errorf("no schema in search_path (%s) exists or is usable by this user, create it first with CREATE SCHEMA", path)
}

// importLegacy 在记录表还是空的、当前库里有早先的记录表 legacyTable 时，把那张表的记录都记到分组 group 名下，
// 返回搬了几条；早先的表留着不动。那张表不分组，所以归第一个在这个库上执行 Up 的分组：一个库只有一个分组时
// 就是它；两个分组共用一个库时 Up 按分组名的顺序执行，记录归排在前面的分组（如 default），另一个分组
// （如 queue）当时被跳过的迁移这次从头执行。
func importLegacy(tx *gorm.DB, driver, group string) (int64, error) {
	var rows []historyRow
	if err := tx.Select("version").Limit(1).Find(&rows).Error; err != nil || len(rows) > 0 {
		return 0, err
	}
	if ok, err := hasTable(tx, driver, legacyTable); err != nil || !ok {
		return 0, err
	}
	// 用一条 INSERT ... SELECT 搬，不把 applied_at 读进程序；名字交给 gorm 按方言加引号，和建表时一致
	q := tx.Statement.Quote
	cols := q("version") + ", " + q("module") + ", " + q("name") + ", " + q("applied_at")
	res := tx.Exec("INSERT INTO "+q(historyTable)+" ("+q("group_name")+", "+cols+") SELECT ?, "+cols+" FROM "+q(legacyTable), group)
	return res.RowsAffected, res.Error
}

// checkLegacy 核对早先的记录表：记录都搬到记录表以后（importLegacy 只在记录表还是空的时候搬一次），早先的表里又有了
// 新记录，说明退回早先的版本执行过迁移，返回列出这些记录的 ErrLegacyRecords。按序号、模块和名字比较，不看分组：
// 早先的表不分组，两个分组共用一个库时分不清是谁的。没有早先的表、记录还没搬时返回 nil。
func checkLegacy(tx *gorm.DB, driver string) error {
	for _, table := range []string{historyTable, legacyTable} {
		if ok, err := hasTable(tx, driver, table); err != nil || !ok {
			return err
		}
	}
	var applied, legacy []historyRow
	if err := tx.Select("version", "module", "name").Find(&applied).Error; err != nil || len(applied) == 0 {
		return err
	}
	if err := tx.Table(legacyTable).Select("version", "module", "name").Find(&legacy).Error; err != nil {
		return err
	}
	legacy = slices.DeleteFunc(legacy, func(r historyRow) bool { return slices.Contains(applied, r) })
	if len(legacy) == 0 {
		return nil
	}
	slices.SortFunc(legacy, func(a, b historyRow) int { return cmp.Compare(a.Version, b.Version) })
	missing := make([]string, len(legacy))
	for i, r := range legacy {
		missing[i] = fmt.Sprintf("%0*d %s of module %s", versionDigits, r.Version, r.Name, r.Module)
	}
	return fmt.Errorf("%w: %s; an older drugox applied them after the upgrade: add them to %s so they do not run twice, or delete them from %s to run them again",
		ErrLegacyRecords, strings.Join(missing, ", "), historyTable, legacyTable)
}

// appliedRows 返回分组 group 在当前库的记录，不排序，没有时还没执行过。
// 没有记录表，或者记录表还是空的、而库里有早先的记录表时（升级后还没执行过 Up），返回早先的表的序号，
// 所以 Status 不用先建表、搬记录也能看到进度；那张表不分组，分不清是哪个分组的迁移，不带名字，也就不核对。
func appliedRows(tx *gorm.DB, driver, group string) ([]historyRow, error) {
	ok, err := hasTable(tx, driver, historyTable)
	if err != nil {
		return nil, err
	}
	var rows []historyRow
	if ok {
		// 列名交给 gorm 加引号；表不大（一个迁移一行），整张读出来再挑
		cols := []string{"group_name", "version", "module", "name"}
		if ok, err := hasChecksum(tx, driver); err != nil {
			return nil, err
		} else if ok {
			cols = append(cols, "checksum")
		}
		if err := tx.Select(cols).Find(&rows).Error; err != nil {
			return nil, err
		}
	}
	if len(rows) == 0 {
		if ok, err := hasTable(tx, driver, legacyTable); err != nil || !ok {
			return nil, err
		}
		err := tx.Table(legacyTable).Select("version").Find(&rows).Error
		return rows, err
	}
	return slices.DeleteFunc(rows, func(r historyRow) bool { return r.Group != group }), nil
}

// appliedVersion 返回 rows 里最大的序号，即已执行到的序号，0 表示还没执行过。
func appliedVersion(rows []historyRow) int {
	version := 0
	for _, r := range rows {
		version = max(version, r.Version)
	}
	return version
}

// checkApplied 核对记录 rows 和现在的迁移 steps，返回序号最小的一处对不上（ErrMismatch），都对得上时返回 nil。
// 序号比文件多的记录不核对：数据库比代码新。
func checkApplied(rows []historyRow, steps []step) error {
	applied := make(map[int]historyRow, len(rows))
	for _, r := range rows {
		applied[r.Version] = r
	}
	for _, s := range steps {
		r, ok := applied[s.version]
		switch {
		case !ok || r.Name == "":
		case r.Name != s.name || r.Module != s.module:
			return fmt.Errorf("%w: version %0*d was applied as %s of module %s, but the file is now %s; "+
				"restore the applied file and give the new migration the next number", ErrMismatch, versionDigits, s.version, r.Name, r.Module, s.file)
		case r.Checksum != "" && r.Checksum != s.checksum():
			return fmt.Errorf("%w: %s was changed after it was applied; restore it and put the change in a new migration", ErrMismatch, s.file)
		}
	}
	return nil
}

// record 在记录表里插入分组 group 执行完的迁移 s。
func record(tx *gorm.DB, group string, s step) error {
	return tx.Create(&historyRow{Group: group, Version: s.version, Module: s.module, Name: s.name, Checksum: s.checksum(), AppliedAt: time.Now().UTC()}).Error
}
