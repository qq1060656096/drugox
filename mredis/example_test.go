package mredis_test

import (
	"context"
	"fmt"
	"time"

	"github.com/qq1060656096/drugox/mcache"
	_ "github.com/qq1060656096/drugox/mcache/redis" // 注册 mcache 的 redis 驱动；应用需要空导入它
	"github.com/qq1060656096/drugox/mredis"
)

// 按名字取客户端。创建客户端不会连接 Redis，启动时用 Ping 检查连通性。
// 需要能连上 Redis，所以本示例只编译、不运行。
func ExampleNew() {
	m, err := mredis.New(mredis.Config{
		"default": {Addrs: []string{"127.0.0.1:6379"}, DialTimeout: 5 * time.Second},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer m.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.Ping(ctx); err != nil {
		fmt.Println(err)
		return
	}

	rdb := m.MustClient("default") // 启动装配阶段取一次，之后复用
	err = rdb.Set(ctx, "greeting", "hello", time.Minute).Err()
	fmt.Println(err)
}

// mcache 的 redis 驱动通过 mcache.Env.Redis 按名字取客户端，直接传入 Manager.Client。
// 关闭时先关 mcache 再关 mredis。需要能连上 Redis，所以本示例只编译、不运行。
func ExampleManager_Client_cache() {
	m, err := mredis.New(mredis.Config{"default": {Addrs: []string{"127.0.0.1:6379"}}})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer m.Close()

	cm, err := mcache.New(mcache.Config{
		Prefix: "myshop",
		Bins: map[string]mcache.BinConfig{
			"default": {Driver: "redis", TTL: time.Hour, Options: map[string]any{"connection": "default"}},
		},
	}, mcache.Env{Redis: m.Client})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer cm.Close()

	err = cm.MustBin("default").Set(context.Background(), "greeting", []byte("hello"), 0)
	fmt.Println(err)
}

// 配置写错时，Validate 一次返回所有错误，按客户端名排序，每条都带配置路径。
func ExampleConfig_Validate() {
	err := mredis.Config{
		"default": {Addrs: []string{"127.0.0.1:6379", ""}},
		"queue":   {ReadTimeout: -time.Second},
	}.Validate()
	fmt.Println(err)
	// Output:
	// redis.default.addrs[1]: must not be empty
	// redis.queue.addrs: required
	// redis.queue.read_timeout: must not be negative
}
