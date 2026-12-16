package mmigrate

import (
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
)

// historyTable 是记录表名，每个目标库一张。
const historyTable = "mmigrate_history"

// historyRow 是记录表的一行：执行完的一个迁移。只插入，不更新。
type historyRow struct {
	// Version 是迁移序号，一个库里的迁移只有一条序号线，序号不重复。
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

// hasHistory 判断方言为 driver 的当前库里有没有记录表。
// gorm-oracle 的 HasTable 只查登录用户的表，Use 切到别的 schema 后要查当前 schema。
func hasHistory(tx *gorm.DB, driver string) (bool, error) {
	if driver == "oracle" {
		var n int64
		// mdb 的 Oracle 驱动不给名字加引号，表名存成大写
		err := tx.Raw("SELECT COUNT(*) FROM ALL_TABLES WHERE OWNER = SYS_CONTEXT('USERENV', 'CURRENT_SCHEMA') AND TABLE_NAME = '" + strings.ToUpper(historyTable) + "'").Row().Scan(&n)
		return n > 0, err
	}
	return tx.Migrator().HasTable(&historyRow{}), nil
}

// ensureHistory 在当前库里没有记录表时建表，表结构由 gorm 按方言生成。
func ensureHistory(tx *gorm.DB, driver string) error {
	ok, err := hasHistory(tx, driver)
	if err != nil || ok {
		return err
	}
	return tx.Migrator().CreateTable(&historyRow{})
}

// appliedVersion 返回当前库已执行到的序号，即记录里最大的序号，0 表示还没执行过。
func appliedVersion(tx *gorm.DB) (int, error) {
	var versions []int
	err := tx.Model(&historyRow{}).Pluck("version", &versions).Error
	if err != nil || len(versions) == 0 {
		return 0, err
	}
	return slices.Max(versions), nil
}

// record 在记录表里插入执行完的迁移 s。
func record(tx *gorm.DB, s step) error {
	return tx.Create(&historyRow{Version: s.version, Module: s.module, Name: s.name, AppliedAt: time.Now().UTC()}).Error
}
