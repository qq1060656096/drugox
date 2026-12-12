// Package mredis 按名字管理多个 go-redis 客户端（github.com/redis/go-redis/v9）。
//
// 缓存、分布式锁、队列等需要 Redis 的地方都从这里取客户端，同一个名字始终是同一个客户端，
// 共用一个连接池。本包只管理客户端，不提供锁、队列等功能。
//
// # 配置
//
//	redis:
//	  default:                       # 客户端名
//	    addrs: ["${REDIS_ADDR}"]     # 一个地址是单机；多个地址是集群；配了 master_name 是哨兵
//	    username: ""
//	    password: "${REDIS_PASSWORD:-}"
//	    db: 0                        # 集群模式下不起作用
//	    master_name: ""              # 哨兵模式的主节点名，此时 addrs 是哨兵地址
//	    pool_size: 0                 # 0 用 go-redis 默认值
//	    min_idle_conns: 0
//	    dial_timeout: 5s
//	    read_timeout: 3s
//	    write_timeout: 3s
//
// 客户端用 redis.NewUniversalClient 创建：配了 master_name 时是哨兵客户端，
// addrs 有多个地址时是集群客户端（*redis.ClusterClient），否则是单机客户端（*redis.Client）。
// 数值和时间为 0 时使用 go-redis 的默认值，不能为负。
//
// # 和 Drupal 的对应关系
//
// Drupal 的 redis 模块只有一个连接，mredis 按名字管理多个客户端：
//
//	Drupal（redis 模块）                  mredis
//	$settings['redis.connection']         redis.<客户端名>
//	ClientFactory::getClient()            Manager.Client(name)
//
// # 用法
//
//	m, err := mredis.New(cfg)
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//	if err := m.Ping(ctx); err != nil { // 创建客户端不会连接 Redis，启动时用 Ping 检查
//		return err
//	}
//
//	rdb := m.MustClient("default") // 启动装配阶段取一次，之后复用
//	err = rdb.Set(ctx, "k", "v", time.Minute).Err()
//
// mcache 包的 redis 驱动通过 mcache.Env.Redis 按名字取客户端，直接传入 Manager.Client：
//
//	cm, err := mcache.New(cacheCfg, mcache.Env{Redis: m.Client})
//
// 没有配置的客户端名，Client 返回 ErrClientNotFound。
package mredis
