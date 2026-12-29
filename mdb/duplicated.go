package mdb

import (
	"errors"
	"slices"

	"gorm.io/gorm"
)

// IsDuplicatedKey 报告 err 是不是撞上了主键或唯一索引。db 是执行这条 SQL 的句柄，由它的驱动识别错误，
// 不需要打开 GORM 的 TranslateError。包装过的错误也能识别。
//
// PostgreSQL 的事务里撞上之后，整个事务都不能再用，要等它回滚后再查已有的那一行。
func IsDuplicatedKey(db *gorm.DB, err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	t, ok := db.Dialector.(gorm.ErrorTranslator)
	return ok && isDuplicatedKey(t, err)
}

// isDuplicatedKey 逐层判断：驱动的 Translate 只认没有包装过的错误。
func isDuplicatedKey(t gorm.ErrorTranslator, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(t.Translate(err), gorm.ErrDuplicatedKey) {
		return true
	}
	switch e := err.(type) {
	case interface{ Unwrap() error }:
		return isDuplicatedKey(t, e.Unwrap())
	case interface{ Unwrap() []error }:
		return slices.ContainsFunc(e.Unwrap(), func(err error) bool { return isDuplicatedKey(t, err) })
	}
	return false
}
