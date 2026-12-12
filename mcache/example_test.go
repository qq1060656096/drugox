package mcache_test

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/qq1060656096/drugox/mcache"
	_ "github.com/qq1060656096/drugox/mcache/memory" // 注册 memory 驱动；app 已经空导入了内置驱动
	"github.com/qq1060656096/drugox/mtenant"
)

// Remember 先读缓存，没有就调用 fn 并写入缓存。
func ExampleRemember() {
	m, err := mcache.New(mcache.Config{
		Prefix: "myshop",
		Bins: map[string]mcache.BinConfig{
			"local": {Driver: "memory", TTL: time.Minute, Options: map[string]any{"max_entries": 1000}},
		},
	}, mcache.Env{})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer m.Close()

	c := m.MustBin("local") // 启动装配阶段取一次，之后复用
	ctx := context.Background()

	type user struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	calls := 0
	load := func(ctx context.Context) (user, error) {
		calls++ // 实际项目里是查数据库
		return user{ID: 1, Name: "Gopher"}, nil
	}

	for range 2 {
		// ttl 为 0 时用 bin 的默认过期时间（这里是 1 分钟）
		u, err := mcache.Remember(ctx, c, "user:1", 0, load)
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(u.Name, "calls:", calls)
	}

	// 数据修改后删除缓存，下次再读会重新调用 fn
	if err := c.Delete(ctx, "user:1"); err != nil {
		fmt.Println(err)
		return
	}
	_, err = c.Get(ctx, "user:1")
	fmt.Println(errors.Is(err, mcache.ErrMiss))
	// Output:
	// Gopher calls: 1
	// Gopher calls: 1
	// true
}

// 列表页一次读出多个 key，没命中的查库补上，再整批写回。
func ExampleGetMultiJSON() {
	m, err := mcache.New(mcache.Config{
		Bins: map[string]mcache.BinConfig{"local": {Driver: "memory", TTL: time.Minute}},
	}, mcache.Env{})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer m.Close()
	c := m.MustBin("local")
	ctx := context.Background()

	type user struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	if err := mcache.SetJSON(ctx, c, "user:1", user{ID: 1, Name: "Gopher"}, 0); err != nil {
		fmt.Println(err)
		return
	}

	keys := []string{"user:1", "user:2"}
	users, err := mcache.GetMultiJSON[user](ctx, c, keys...) // 一次往返，没命中的 key 不在结果里
	if err != nil {
		fmt.Println(err)
		return
	}
	missed := map[string]user{}
	for _, k := range keys {
		if _, ok := users[k]; !ok {
			missed[k] = user{ID: 2, Name: "Alice"} // 实际项目里是按 id 批量查数据库
		}
	}
	// 整批用同一个过期时间写回；ttl 为 0 时用 bin 的默认值。每项不同时用 SetMultiJSON
	if err := mcache.SetMultiTTLJSON(ctx, c, missed, 0); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("hit:", len(users), "missed:", len(missed))

	users, _ = mcache.GetMultiJSON[user](ctx, c, keys...)
	fmt.Println(users["user:1"].Name, users["user:2"].Name)
	// Output:
	// hit: 1 missed: 1
	// Gopher Alice
}

// scope: tenant 的 bin 按 ctx 里的租户 ID 隔离，ctx 里没有租户 ID 时返回 ErrNoTenant。
func ExampleCache_tenantScope() {
	m, err := mcache.New(mcache.Config{
		Prefix: "myshop",
		Bins: map[string]mcache.BinConfig{
			"tenant_data": {Driver: "memory", Scope: mcache.ScopeTenant},
		},
	}, mcache.Env{})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer m.Close()
	c := m.MustBin("tenant_data")

	// 请求链路里由 tenant 中间件放进 ctx；这里手动放
	acme := mtenant.WithID(context.Background(), "acme")
	globex := mtenant.WithID(context.Background(), "globex")

	if err := c.Set(acme, "settings", []byte("acme settings"), 0); err != nil {
		fmt.Println(err)
		return
	}
	v, err := c.Get(acme, "settings")
	fmt.Println(string(v), err)

	_, err = c.Get(globex, "settings") // 同一个 key，别的租户看不到
	fmt.Println(errors.Is(err, mcache.ErrMiss))

	_, err = c.Get(context.Background(), "settings") // 没有租户 ID
	fmt.Println(errors.Is(err, mcache.ErrNoTenant))
	// Output:
	// acme settings <nil>
	// true
	// true
}
