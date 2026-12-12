package app

// 空导入框架自带的驱动：核心包不导入驱动包，由 app 统一导入，
// 配置里就可以直接写 driver: mysql、driver: memory、driver: redis、driver: null，队列连接可以写 driver: database。
import (
	_ "github.com/qq1060656096/drugox/mcache/memory"
	_ "github.com/qq1060656096/drugox/mcache/null"
	_ "github.com/qq1060656096/drugox/mcache/redis"
	_ "github.com/qq1060656096/drugox/mdb/mysql"
	_ "github.com/qq1060656096/drugox/mqueue/database"
)
