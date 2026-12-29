package mmigrate_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/mysql" // 注册 mdb 的 mysql 驱动
	"github.com/qq1060656096/drugox/mmigrate"
)

// ParseFile 解析迁移文件名的各部分，String 把它们拼回文件名。
func ExampleParseFile() {
	f, ok := mmigrate.ParseFile("000003_20261211_add_order_note.order.mysql.sql")
	fmt.Println(ok, f.Version, f.Date, f.Name, f.Module, f.Driver)

	f.Driver = mmigrate.Generic
	fmt.Println(f)
	// Output:
	// true 3 20261211 add_order_note order mysql
	// 000003_20261211_add_order_note.order._.sql
}

// Create 在分组目录里生成空的迁移文件，序号是目录里已有的最大序号加 1，日期是 now 的日期。
// 不传驱动名时生成通用的 ._.sql，传了时每种数据库一个文件。
func ExampleCreate() {
	root, err := os.MkdirTemp("", "mmigrate-example")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(root)

	dir := filepath.Join(root, "migrations/default")
	now := time.Date(2026, 12, 11, 10, 30, 0, 0, time.UTC)
	for _, c := range []struct {
		module  string
		name    string
		drivers []string
	}{
		{module: "order", name: "create_order_settings", drivers: []string{"mysql", "postgres"}},
		{module: "user", name: "add_users_email"},
	} {
		paths, err := mmigrate.Create(dir, c.module, c.name, now, c.drivers...)
		if err != nil {
			fmt.Println(err)
			return
		}
		for _, p := range paths {
			fmt.Println(filepath.Base(p))
		}
	}
	// Output:
	// 000001_20261211_create_order_settings.order.mysql.sql
	// 000001_20261211_create_order_settings.order.postgres.sql
	// 000002_20261211_add_users_email.user._.sql
}

// 在 database 配置的目标库上执行迁移：登记了库的连接每个库各执行一遍，
// 配置里没有的分组跳过并记一条 warn。需要能连上 MySQL，所以本示例只编译、不运行。
func ExampleMigrator() {
	db, err := mdb.New(context.Background(), mdb.Config{
		"default": {"default": {Driver: "mysql", DSN: "root:secret@tcp(127.0.0.1:3306)/shop"}},
		"business": {"cluster_1": {
			Driver: "mysql",
			DSN:    "root:secret@tcp(127.0.0.1:3306)/",
		}},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer db.Close()

	// 迁移目录下每个子目录是一个分组；每个库一张记录表 mmigrate_applied。
	// 实际项目里迁移目录用 embed 嵌入程序，见包文档
	m := mmigrate.New(db, os.DirFS("migrations"), mmigrate.WithDatabases("business", "cluster_1", "tenant_1", "tenant_2"))

	ctx := context.Background()
	if err := m.Up(ctx, mmigrate.Filter{}); err != nil { // 全部
		fmt.Println(err)
		return
	}
	statuses, err := m.Status(ctx, mmigrate.Filter{Group: "business"})
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, s := range statuses {
		fmt.Println(s.Target.Database, s.Driver, s.Version, len(s.Pending))
	}
	// 只处理一个租户库
	if err := m.Up(ctx, mmigrate.Filter{Group: "business", Database: "tenant_2"}); err != nil {
		fmt.Println(err)
	}
}
