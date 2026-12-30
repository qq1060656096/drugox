// Package idbtest 给模块的测试准备数据库和缓存：Open 建一个临时库、执行项目 migrations 里 default 分组的迁移，
// 返回库管理器和模块用的连接；Cache 返回进程内缓存。模块的测试只用本包，不用自己连库、建表。
//
// 包名里的 i 表示 infra：项目自己的基础库都放在 internal/infra/，包名以 i 开头。
//
// SQLite 项目用临时文件，不需要外部服务。其他数据库的项目要设置环境变量，没设置时跳过用到数据库的测试
// （go test 照样显示 ok；make test 默认连 make up 启动的数据库，不会跳过）；
// 每个测试建自己的库（PostgreSQL、Oracle 是 schema），结束后删掉：
//
//   - MySQL：IDB_TEST_MYSQL_DSN，不带库名、能建库删库，如 root:secret@tcp(127.0.0.1:3306)/?parseTime=true
//   - PostgreSQL：IDB_TEST_POSTGRES_DSN，连到一个库、能在里面建删 schema，它的 public 里不要有业务表（原因见 Conn），
//     如 postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable
//   - SQL Server：IDB_TEST_SQLSERVER_DSN，不带库名、能建库删库，如 sqlserver://sa:secret@127.0.0.1:1433?encrypt=disable
//   - Oracle：IDB_TEST_ORACLE_DSN，能建删用户、在别的 schema 里建表读写，如 oracle://system:secret@127.0.0.1:1521/FREEPDB1
//
// 测试要用别的分组、多个连接时，用 Conn 自己拼数据库配置：每调用一次建一个临时库，返回连到它的连接配置。
package idbtest
