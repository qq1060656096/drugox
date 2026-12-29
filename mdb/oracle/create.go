package oracle

import (
	"errors"
	"fmt"

	gormoracle "github.com/oracle-samples/gorm-oracle/oracle"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// uniqueViolation 是撞上唯一索引的错误码 ORA-00001。
const uniqueViolation = 1

// dialector 是 gorm-oracle 的方言，换掉插入（见 create），并识别撞上唯一索引的错误。
type dialector struct {
	*gormoracle.Dialector
}

// Initialize 初始化 gorm-oracle 的方言，再把插入换成 create。
func (d dialector) Initialize(db *gorm.DB) error {
	if err := d.Dialector.Initialize(db); err != nil {
		return err
	}
	return db.Callback().Create().Replace("gorm:create", create)
}

// Translate 把撞上唯一索引的错误换成 gorm.ErrDuplicatedKey，保留原始错误。gorm-oracle 没有实现它。
func (dialector) Translate(err error) error {
	if isUniqueViolation(err) {
		return fmt.Errorf("%w: %w", gorm.ErrDuplicatedKey, err)
	}
	return err
}

// create 用 gorm-oracle 执行插入；clause.OnConflict 写了 DoNothing 却撞上唯一索引时再执行一次。
//
// gorm-oracle 把 OnConflict 写成 MERGE。两个事务同时插入同一个值时，后一个看不到前一个没提交的行，
// 等前一个提交后就撞上唯一索引。Oracle 只撤销出错的这一条语句，事务还能用；再执行一次时已经看得到那一行，
// 什么都不做。撞上的是别的唯一索引时，再执行一次还是同样的错误，照样返回。
func create(db *gorm.DB) {
	gormoracle.Create(db)
	on, _ := db.Statement.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	if !on.DoNothing || !isUniqueViolation(db.Error) {
		return
	}
	db.Error = nil
	db.Statement.SQL.Reset()
	db.Statement.Vars = nil
	gormoracle.Create(db)
}

// isUniqueViolation 报告 err 是不是撞上唯一索引。
func isUniqueViolation(err error) bool {
	var oraErr interface{ Code() int } // *godror.OraErr
	return errors.As(err, &oraErr) && oraErr.Code() == uniqueViolation
}
