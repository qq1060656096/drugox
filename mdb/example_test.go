package mdb_test

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/mysql"
	_ "github.com/qq1060656096/drugox/mdb/sqlite"
)

// 一个连接对应一个池，普通读写和事务都用原生 GORM。
func ExampleNew() {
	m, err := mdb.New(context.Background(), mdb.Config{
		"account": {"master": {Driver: "sqlite", DSN: ":memory:", MaxOpenConns: 1}},
	})
	if err != nil {
		panic(err)
	}
	defer m.Close()

	db := m.MustConn("account", "master").DB()
	var value string
	err = db.Transaction(func(tx *gorm.DB) error {
		return tx.Raw("SELECT 'ready'").Scan(&value).Error
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(value)
	// Output: ready
}

// 运行中添加连接池，成功后可以直接使用返回的连接。
func ExampleManager_AddConn() {
	m, err := mdb.New(context.Background(), nil)
	if err != nil {
		panic(err)
	}
	defer m.Close()
	cfg := mdb.ConnConfig{Driver: "sqlite", DSN: ":memory:", MaxOpenConns: 1}
	shop, err := m.AddConn(context.Background(), "business", "shop_01", cfg)
	if err != nil {
		panic(err)
	}
	fmt.Println(shop == m.MustConn("business", "shop_01"))
	// Output: true
}

// 通过驱动从已有连接派生独立配置。这个例子需要能连接 MySQL。
func ExampleConnection_WithDatabase() {
	m, err := mdb.New(context.Background(), mdb.Config{"business": {"default": {
		Driver: "mysql", DSN: "root@tcp(localhost:3306)/?parseTime=true", MaxOpenConns: 10,
	}}})
	if err != nil {
		panic(err)
	}
	defer m.Close()
	cfg, err := m.MustConn("business", "default").WithDatabase("shop_01")
	if err != nil {
		panic(err)
	}
	_, err = m.AddConn(context.Background(), "business", "shop_01", cfg)
	if err != nil {
		panic(err)
	}
}

// 在调用方已固定的连接上切库，再使用原生事务。这个例子需要能连接 MySQL。
func ExampleConnection_Use() {
	m, err := mdb.New(context.Background(), mdb.Config{"business": {"cluster_1": {
		Driver: "mysql", DSN: "root@tcp(localhost:3306)/?parseTime=true",
	}}})
	if err != nil {
		panic(err)
	}
	defer m.Close()
	c := m.MustConn("business", "cluster_1")
	err = c.DB().WithContext(context.Background()).Connection(func(pinned *gorm.DB) error {
		db, err := c.Use(pinned, "shop_01")
		if err != nil {
			return err
		}
		return db.Transaction(func(tx *gorm.DB) error {
			return tx.Exec("UPDATE orders SET status = ? WHERE id = ?", "paid", 1).Error
		})
	})
	if err != nil {
		panic(err)
	}
}

// 同一个仓储方法可以参与事务，也可以直接使用入口绑定的默认库。
func ExampleDatabase_Transaction() {
	m, err := mdb.New(context.Background(), mdb.Config{"default": {"default": {Driver: "sqlite", DSN: ":memory:", MaxOpenConns: 1}}})
	if err != nil {
		panic(err)
	}
	defer m.Close()
	root := m.MustDefault().DB()
	if err := root.Exec("CREATE TABLE orders (id INTEGER)").Error; err != nil {
		panic(err)
	}
	ctx := mdb.Default.WithDB(context.Background(), root)
	save := func(ctx context.Context, id int) error {
		db, err := mdb.Default.DB(ctx)
		if err != nil {
			return err
		}
		return db.Exec("INSERT INTO orders VALUES (?)", id).Error
	}
	err = mdb.Default.Transaction(ctx, func(tx context.Context) error {
		if err := save(tx, 1); err != nil {
			return err
		}
		return save(tx, 2)
	})
	if err != nil {
		panic(err)
	}
	var count int64
	if err := root.Table("orders").Count(&count).Error; err != nil {
		panic(err)
	}
	fmt.Println(count)
	// Output: 2
}
