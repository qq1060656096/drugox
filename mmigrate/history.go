package mmigrate

import (
	"strings"
	"time"

	"gorm.io/gorm"
)

// historyTable 是记录表名，每个目标库一张，几个分组的目标是同一个库时共用。
const historyTable = "mmigrate_applied"

// legacyTable 是早先的记录表名：那张表不分组，一个库只能有一个分组的迁移。只在 importLegacy 和
// appliedVersion 里读，不再写。
const legacyTable = "mmigrate_history"

// historyRow 是记录表的一行：一个分组执行完的一个迁移。只插入，不更新。
type historyRow struct {
	// Group 是迁移所在的分组。每个分组一条序号线：两个分组的目标是同一个库时（如业务库和队列库配成同一个），
	// 各看各的记录。列名不叫 group：它在 SQL 里是保留字。
	Group string `gorm:"column:group_name;primaryKey;size:128"`
	// Version 是迁移序号，一个分组里不重复。
	Version int `gorm:"primaryKey;autoIncrement:false"`
	// Module 是迁移文件名里的模块，只写不读，让人看出是哪个模块的迁移。
	Module string `gorm:"size:64;not null"`
	// Name 是迁移文件名里的 <日期>_<名字>，只写不读，让人看出执行的是哪个迁移。
	Name string `gorm:"size:255;not null"`
	// AppliedAt 是执行完的时间（UTC），只写不读：MySQL 的 DSN 没开 parseTime 时读不出 time.Time。
	AppliedAt time.Time `gorm:"not null"`
}

// TableName 返回记录表名。
func (historyRow) TableName() string { return historyTable }

// hasTable 判断方言为 driver 的当前库里有没有表 table。
// gorm-oracle 的 HasTable 只查登录用户的表，Use 切到别的 schema 后要查当前 schema。
func hasTable(tx *gorm.DB, driver, table string) (bool, error) {
	if driver == "oracle" {
		var n int64
		// mdb 的 Oracle 驱动不给名字加引号，表名存成大写
		err := tx.Raw("SELECT COUNT(*) FROM ALL_TABLES WHERE OWNER = SYS_CONTEXT('USERENV', 'CURRENT_SCHEMA') AND TABLE_NAME = '" + strings.ToUpper(table) + "'").Row().Scan(&n)
		return n > 0, err
	}
	return tx.Migrator().HasTable(table), nil
}

// ensureHistory 在当前库里没有记录表时建表，表结构由 gorm 按方言生成；再把早先的记录表里的记录搬过来
// （importLegacy），返回搬了几条。
func ensureHistory(tx *gorm.DB, driver, group string) (imported int64, err error) {
	ok, err := hasTable(tx, driver, historyTable)
	if err != nil {
		return 0, err
	}
	if !ok {
		if err := tx.Migrator().CreateTable(&historyRow{}); err != nil {
			return 0, err
		}
	}
	return importLegacy(tx, driver, group)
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

// appliedVersion 返回分组 group 在当前库已执行到的序号，即它的记录里最大的序号，0 表示还没执行过。
// 没有记录表，或者记录表还是空的、而库里有早先的记录表时（升级后还没执行过 Up），按早先的表算，
// 所以 Status 不用先建表、搬记录也能看到进度。
func appliedVersion(tx *gorm.DB, driver, group string) (int, error) {
	ok, err := hasTable(tx, driver, historyTable)
	if err != nil {
		return 0, err
	}
	var rows []historyRow
	if ok {
		// 列名交给 gorm 加引号；表不大（一个迁移一行），整张读出来再挑
		if err := tx.Select("group_name", "version").Find(&rows).Error; err != nil {
			return 0, err
		}
	}
	if len(rows) == 0 {
		if ok, err := hasTable(tx, driver, legacyTable); err != nil || !ok {
			return 0, err
		}
		if err := tx.Table(legacyTable).Select("version").Find(&rows).Error; err != nil {
			return 0, err
		}
		group = "" // 早先的表没有分组列，读出来的 Group 都是空的
	}
	version := 0
	for _, r := range rows {
		if r.Group == group {
			version = max(version, r.Version)
		}
	}
	return version, nil
}

// record 在记录表里插入分组 group 执行完的迁移 s。
func record(tx *gorm.DB, group string, s step) error {
	return tx.Create(&historyRow{Group: group, Version: s.version, Module: s.module, Name: s.name, AppliedAt: time.Now().UTC()}).Error
}
