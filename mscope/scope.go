package mscope

import (
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

var (
	// ErrDatabaseNotFound 表示作用域中没有指定的数据库。
	ErrDatabaseNotFound = errors.New("mscope: database not found")
	// ErrDuplicateDatabase 表示作用域中已经有同名的数据库。
	ErrDuplicateDatabase = errors.New("mscope: duplicate database")
	// ErrInvalidDatabase 表示添加的数据库没有名字，或者句柄为 nil。
	ErrInvalidDatabase = errors.New("mscope: invalid database")
)

// Target 是作用域里一个库的位置，就是 mdb.Target。
type Target = mdb.Target

// scopedDB 是当前作用域内可用的数据库。
type scopedDB struct {
	target Target
	db     *gorm.DB
}

// Scope 是一次调用的数据库访问作用域，用 New 创建。
type Scope struct {
	dbs map[string]*scopedDB
}

// New 创建一个空的数据库访问作用域。
func New() *Scope {
	return &Scope{dbs: make(map[string]*scopedDB)}
}

// Add 添加一个数据库：name 是下层取库用的名字，target 是它的位置，db 是已经选好库的句柄。
// target 只是记下来给 Target 返回，不检查 db 是不是真的连着它。
//
// name 为空或 db 为 nil 时返回 ErrInvalidDatabase；name 已经添加过时返回 ErrDuplicateDatabase，原来的不变。
func (s *Scope) Add(name string, target Target, db *gorm.DB) error {
	if name == "" {
		return fmt.Errorf("%w: empty name", ErrInvalidDatabase)
	}
	if db == nil {
		return fmt.Errorf("%w: %q is nil", ErrInvalidDatabase, name)
	}
	if s.Has(name) {
		return fmt.Errorf("%w %q", ErrDuplicateDatabase, name)
	}
	s.dbs[name] = &scopedDB{target: target, db: db}
	return nil
}

// Has 判断指定的数据库是否存在。
func (s *Scope) Has(name string) bool {
	_, ok := s.dbs[name]
	return ok
}

// DB 返回指定的数据库句柄，就是 Add 时传进来的那个；不存在时返回 ErrDatabaseNotFound。
func (s *Scope) DB(name string) (*gorm.DB, error) {
	d, err := s.lookup(name)
	if err != nil {
		return nil, err
	}
	return d.db, nil
}

// Target 返回指定的数据库位置，可以用来写日志、排查问题；不存在时返回 ErrDatabaseNotFound。
func (s *Scope) Target(name string) (Target, error) {
	d, err := s.lookup(name)
	if err != nil {
		return Target{}, err
	}
	return d.target, nil
}

// lookup 查找名为 name 的数据库。
func (s *Scope) lookup(name string) (*scopedDB, error) {
	d, ok := s.dbs[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrDatabaseNotFound, name)
	}
	return d, nil
}
