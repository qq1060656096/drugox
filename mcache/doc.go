// Package mcache 照 Drupal 的 cache bin 管理缓存：每个 bin 单独配置驱动、默认过期时间和隔离范围，
// key 自动加前缀，bin 可以设为按租户隔离。
//
// 驱动照 database/sql 的方式注册：驱动包在 init() 里调用 Register，本包不导入任何驱动，
// 由应用空导入，例如：
//
//	import (
//		_ "github.com/qq1060656096/drugox/mcache/memory"
//		_ "github.com/qq1060656096/drugox/mcache/null"
//		_ "github.com/qq1060656096/drugox/mcache/redis"
//	)
//
// 内置三个驱动：memory（进程内，LRU）、redis、null（什么都不存，用来关掉某个 bin）。
//
// # 配置
//
//	cache:
//	  prefix: myshop                 # 全局前缀，通常写应用名
//	  bins:
//	    default:
//	      driver: redis
//	      scope: global              # global（默认）/ tenant
//	      ttl: 1h                    # 默认过期时间；0 或不写表示不过期
//	      connection: default        # redis 驱动的参数：用哪个 redis 客户端（通过 Env.Redis 按名字取）
//	    local:
//	      driver: memory
//	      max_entries: 10000         # memory 驱动的参数；0 表示不限
//
// bin 名只能是小写字母、数字、下划线。driver、scope、ttl 之外的 key 都是驱动自己的参数，
// 驱动不认识的参数会让 New 报错。
//
// # key 格式
//
//	global：<prefix>:<bin>:<key>
//	tenant：<prefix>:<bin>:t:<租户ID>:<key>
//
// prefix 为空时 key 里不带 <prefix>: 这一段。多个应用共用一个 Redis 时，每个应用要配置不同的 prefix。
//
// # 和 Drupal 的对应关系
//
//	Drupal                                   drugox
//	cache bin（cache.default、cache.render） cache.bins.<名字>，Manager.Bin(name)
//	CacheBackendInterface                    Cache
//	get()                                    Cache.Get，没有时返回 ErrMiss
//	getMultiple()                            Cache.GetMulti，没命中的 key 不在结果里
//	set()                                    Cache.Set，ttl 为 0 时用 bin 的默认值
//	setMultiple()                            Cache.SetMulti（每项单独过期时间）、Cache.SetMultiTTL（整批一个）
//	delete()、deleteMultiple()               Cache.Delete(ctx, keys...)
//	deleteAll()                              Cache.DeleteAll
//	NullBackend                              null 驱动
//	settings.php 里给 bin 指定后端            配置里给 bin 写 driver
//
// 下面这些不做：
//
//   - cache tags：要额外保存每个 tag 的失效计数，每次读都要多查一次，主要服务于 Drupal 的实体和渲染缓存。
//     要成批失效时，把这批 key 放进单独的 bin 用 DeleteAll，或者设较短的 ttl。
//   - invalidate() 和 get() 的 $allow_invalid：要给每个值加一层元数据，存储格式会变；
//     它主要用来防击穿，Remember 已经合并了并发请求。
//   - 多级缓存（ChainedFastBackend、BackendChain）：memory bin 在多实例之间不一致，见 memory 驱动的文档。
//   - garbageCollection()、removeBin()：Redis 有原生过期，memory 驱动读到过期就删，还有 LRU 淘汰。
//   - cache contexts、VariationCache：服务于渲染缓存；按租户隔离用 scope: tenant。
//
// # 用法
//
//	m, err := mcache.New(cfg, mcache.Env{Redis: redisManager.Client})
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//
//	c := m.MustBin("default") // 启动装配阶段取一次，之后复用；同一个名字每次返回同一个实例
//	if err := c.Set(ctx, "user:1", data, 0); err != nil { // ttl 为 0 用 bin 的默认值，小于 0 表示不过期
//		return err
//	}
//	b, err := c.Get(ctx, "user:1")
//	if errors.Is(err, mcache.ErrMiss) {
//		// 没有缓存
//	}
//
// 存取结构体用 GetJSON、SetJSON；先读缓存、没有再计算用 Remember：
//
//	u, err := mcache.Remember(ctx, c, "user:1", time.Hour, func(ctx context.Context) (User, error) {
//		return loadUser(ctx, 1)
//	})
//
// Remember 合并同一个 key 的并发计算：热点 key 过期的瞬间，进程内只有一个请求调用 fn，
// 其他请求等它的结果。fn 收到的 ctx 不随调用方取消，fn 里查数据库要自己设超时，详见 Remember。
//
// 列表页一次读多个 key 用 GetMulti，一次往返；没命中的算出来后用 SetMulti 或 SetMultiTTL 写回：
//
//	keys := []string{"user:1", "user:2", "user:3"}
//	got, err := mcache.GetMultiJSON[User](ctx, c, keys...) // 没命中的 key 不在 got 里
//	missed := loadMissing(ctx, keys, got)                   // 查库补上没命中的，返回 map[string]User
//	err = mcache.SetMultiTTLJSON(ctx, c, missed, time.Hour)  // 写回缓存，整批同一个过期时间
//
// JSON 辅助函数的名字是 Cache 的方法名加 JSON：GetMultiJSON、SetMultiJSON、SetMultiTTLJSON。
//
// # 按租户隔离
//
// scope: tenant 的 bin 从 ctx 取租户 ID（mtenant.IDFromContext，通常由 tenant 中间件放进 ctx），
// 拼进 key 里，不同租户的数据互不可见；DeleteAll 只删除当前租户的 key。
// ctx 里没有租户 ID 时 Cache 的所有方法都直接返回 ErrNoTenant（Remember 也一样），
// 不会悄悄读写全局 key。租户 ID 不能通过 mtenant.ValidID 校验时也返回错误。
//
// global 范围的 bin 不看 ctx 里的租户 ID，所有租户共用。
//
// # 编写驱动
//
// 驱动实现 Store：只处理完整 key，不关心前缀和租户；Set 的 ttl、SetMulti 每项的 TTL 小于等于 0 表示不过期；
// key 不存在时 Get 返回 ErrMiss；GetMulti 只返回命中的 key，全部没命中也不返回 ErrMiss；
// DeletePrefix 删除以 prefix 开头的所有 key（DeleteAll 用它）。批量方法能一次往返就一次往返。
// Factory 根据 bin 的驱动参数创建 Store，参数用 DecodeOptions 解码（未知参数报错）；
// 需要 Redis 客户端时用 env.Redis 按名字取，不要自己创建连接。在驱动包的 init() 里注册：
//
//	package mycache
//
//	type options struct {
//		Addr string `mapstructure:"addr"`
//	}
//
//	func init() {
//		mcache.Register("mycache", func(opts map[string]any, env mcache.Env) (mcache.Store, error) {
//			var o options
//			if err := mcache.DecodeOptions(opts, &o); err != nil {
//				return nil, err
//			}
//			if o.Addr == "" {
//				return nil, errors.New("addr is required")
//			}
//			return newStore(o.Addr)
//		})
//	}
//
// 名字重复或 Factory 为 nil 时 Register 会 panic，同 database/sql.Register。
// Factory 返回的错误不需要带包名和 bin 名，New 会统一加上，如 mcache: open bin default: addr is required。
package mcache
