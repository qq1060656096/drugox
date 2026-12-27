package mscope_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/mysql"  // 注册 mysql 驱动
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 注册 sqlite 驱动
	"github.com/qq1060656096/drugox/mscope"
)

// 上层选好库放进作用域，下层按名字取。
func Example() {
	dir, err := os.MkdirTemp("", "mscope")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)

	m, err := mdb.New(mdb.Config{
		"default":  {"default": {Driver: "sqlite", DSN: filepath.Join(dir, "app.db")}},
		"business": {"shop_1": {Driver: "sqlite", DSN: filepath.Join(dir, "shop_1.db")}},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer m.Close()

	// 上层：这次调用用公共库和业务库 shop_1
	ctx := context.Background()
	s := mscope.New()
	for name, target := range map[string]mscope.Target{
		"default":  {Group: "default", Conn: "default"},
		"business": {Group: "business", Conn: "shop_1"},
	} {
		db, err := m.Conn(target.Group, target.Conn)
		if err != nil {
			fmt.Println(err)
			return
		}
		if err := s.Add(name, target, db.WithContext(ctx)); err != nil {
			fmt.Println(err)
			return
		}
	}

	// 下层：只知道名字
	db, err := s.DB("business")
	if err != nil {
		fmt.Println(err)
		return
	}
	var n int
	err = db.Raw("SELECT 1 + 1").Scan(&n).Error
	fmt.Println(n, err)

	target, _ := s.Target("business")
	fmt.Println(target.Group, target.Conn)

	_, err = s.DB("archive")
	fmt.Println(err, errors.Is(err, mscope.ErrDatabaseNotFound))

	// Output:
	// 2 <nil>
	// business shop_1
	// mscope: database not found: "archive" true
}

// 用 mdb.Manager.Use 切库时，作用域在回调里创建，也只在回调里用。
// 需要能连上 MySQL，所以本示例只编译、不运行。
func ExampleScope_Add() {
	m, err := mdb.New(mdb.Config{
		"business": {
			"cluster_1": {
				Driver:       "mysql",
				DSN:          "root:secret@tcp(127.0.0.1:3306)/?parseTime=true", // 不带库名
				MaxOpenConns: 50,
				DBNames:      []string{"shop_1", "shop_2"},
			},
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer m.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	target := mscope.Target{Group: "business", Conn: "cluster_1", Database: "shop_1"}
	err = m.Use(ctx, target.Group, target.Database, func(tx *gorm.DB) error {
		s := mscope.New()
		if err := s.Add("business", target, tx); err != nil {
			return err
		}
		return closeOrder(s, 1)
	})
	fmt.Println(err)
}

// closeOrder 是下层的代码，只按名字取库。
func closeOrder(s *mscope.Scope, id uint64) error {
	db, err := s.DB("business")
	if err != nil {
		return err
	}
	return db.Exec("UPDATE orders SET status = 'closed' WHERE id = ?", id).Error
}
