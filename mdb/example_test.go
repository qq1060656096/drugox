package mdb_test

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/mysql" // 注册 mysql 驱动；应用需要空导入它
)

// 示例用的模型。
type order struct {
	ID  uint64
	Qty int
}

// 单库：按"分组 → 连接"取连接池，约定用 default 分组的 default 连接。
// 需要能连上 MySQL，所以本示例只编译、不运行。
func ExampleNew() {
	m, err := mdb.New(mdb.Config{
		"default": {
			"default": {
				Driver:          "mysql",
				DSN:             "root:secret@tcp(127.0.0.1:3306)/shop?parseTime=true", // 带库名
				MaxIdleConns:    10,
				MaxOpenConns:    100,
				ConnMaxLifetime: 3600, // 秒
			},
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer m.Close()

	db := m.MustDefault() // 即 default 分组的 default 连接；启动装配阶段取一次，之后复用
	var o order
	err = db.WithContext(context.Background()).First(&o, 1).Error
	fmt.Println(err)
}

// 多租户：同一个 MySQL 实例上的租户库共用一个连接池，Use 借一个固定连接，
// 先 USE 到目标库再调用回调。需要能连上 MySQL，所以本示例只编译、不运行。
func ExampleManager_Use() {
	m, err := mdb.New(mdb.Config{
		"business": {
			"cluster_1": {
				Driver:       "mysql",
				DSN:          "root:secret@tcp(127.0.0.1:3306)/?parseTime=true", // 不带库名
				MaxIdleConns: 50,
				MaxOpenConns: 50, // 这个实例上所有租户库共用的上限
				DBNames:      []string{"tenant_1", "tenant_2"},
			},
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer m.Close()

	// 租户 ID 到库名的映射由业务决定；ctx 要带截止时间
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = m.Use(ctx, "business", "tenant_1", func(tx *gorm.DB) error {
		// 回调里只用 tx；不要把 tx 带出回调，不要再调用 Use，不要做慢操作
		return tx.Transaction(func(tx *gorm.DB) error {
			return tx.Create(&order{Qty: 1}).Error
		})
	})
	fmt.Println(err)

	// 新租户开通后登记它的库（只登记，不建库）
	if err := m.AddDatabase("business", "cluster_1", "tenant_3"); err != nil {
		fmt.Println(err)
	}
}

// 配置写错时，Validate 一次返回所有错误，每条都带配置路径。
func ExampleConfig_Validate() {
	err := mdb.Config{
		"business": {
			"cluster_1": {Driver: "mysql", DSN: "root@tcp(10.0.0.1:3306)/", DBNames: []string{"tenant_1"}},
			"cluster_2": {Driver: "mysql", DBNames: []string{"tenant_1"}},
		},
		"Default": {
			"default": {Driver: "postgres", DSN: "postgres://localhost/shop"},
		},
	}.Validate()
	fmt.Println(err)
	// Output:
	// database.Default: mdb: invalid name
	// database.Default.default.driver: mdb: unknown driver "postgres"
	// database.business.cluster_2.dsn: required
	// database.business.cluster_2.db_names[0]: mdb: duplicate database "tenant_1" (already in cluster_1)
}
