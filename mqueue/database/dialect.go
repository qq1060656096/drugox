package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/qq1060656096/drugox/mqueue"
)

// dialect 是数据库的类型，即 gorm 的 Dialector.Name()，和 mdb 配置里的 driver 相同，决定各数据库上写法不同的 SQL。
type dialect string

// 支持的数据库。
const (
	sqlite    dialect = "sqlite"
	mysql     dialect = "mysql"
	postgres  dialect = "postgres"
	sqlserver dialect = "sqlserver"
	oracle    dialect = "oracle"
)

// supported 是错误信息里列出的支持的数据库。
const supported = "sqlite, mysql, postgres, sqlserver and oracle"

// insert 返回往 table 的 cols 列（逗号分隔）插入 values（如 (?, ?, 0), (?, ?, 0)）的语句。
// Oracle 23ai 之前 VALUES 后面只能写一行，多行用 INSERT ALL。
func (d dialect) insert(table, cols, values string) string {
	if d != oracle {
		return "INSERT INTO " + table + " (" + cols + ") VALUES " + values
	}
	var sb strings.Builder
	sb.WriteString("INSERT ALL")
	for _, row := range splitRows(values) {
		sb.WriteString(" INTO " + table + " (" + cols + ") VALUES (" + row + ")")
	}
	sb.WriteString(" SELECT 1 FROM DUAL")
	return sb.String()
}

// insertIgnore 返回往 table 的 cols 列（逗号分隔）插入 values（如 (?, ?, 0), (?, ?, 0)）的语句：
// 主键 keys（逗号分隔）冲突的行不插入、不报错。
// MySQL 没有 DO NOTHING，把第一个主键列更新成它自己；不用 INSERT IGNORE，它会把数据太长等别的错误也变成警告。
// SQL Server、Oracle 没有 ON CONFLICT，用 MERGE，见 merge、mergeOracle。
func (d dialect) insertIgnore(table, cols, keys, values string) string {
	switch d {
	case mysql:
		col, _, _ := strings.Cut(keys, ",")
		return "INSERT INTO " + table + " (" + cols + ") VALUES " + values + " ON DUPLICATE KEY UPDATE " + col + " = " + col
	case sqlserver:
		return merge(table, cols, keys, values, "")
	case oracle:
		return mergeOracle(table, cols, keys, values, "")
	}
	return "INSERT INTO " + table + " (" + cols + ") VALUES " + values + " ON CONFLICT (" + keys + ") DO NOTHING"
}

// upsert 返回往 table 的 cols 列插入 values 的语句：主键 keys 冲突时改为执行 set（如 a = ?, b = ?），
// set 的参数接在 values 的参数后面再传一遍。
func (d dialect) upsert(table, cols, keys, values, set string) string {
	switch d {
	case mysql:
		return "INSERT INTO " + table + " (" + cols + ") VALUES " + values + " ON DUPLICATE KEY UPDATE " + set
	case sqlserver:
		return merge(table, cols, keys, values, set)
	case oracle:
		return mergeOracle(table, cols, keys, values, set)
	}
	return "INSERT INTO " + table + " (" + cols + ") VALUES " + values + " ON CONFLICT (" + keys + ") DO UPDATE SET " + set
}

// merge 返回 SQL Server 上插入或更新的 MERGE 语句，参数同 upsert，set 为空时已经存在的行不改。
// HOLDLOCK 按可串行化锁住主键所在的范围（MERGE 读目标表时加的是互斥的更新锁），两个连接同时插入同一个主键时，
// 后一个等前一个提交后再读，看到这一行，不会都当成不存在去插入而报主键冲突。FORCESEEK 让它按主键查找：
// 多行的 VALUES 默认对每一行扫一遍整张表，HOLDLOCK 下锁住整张表的范围，表在两次扫描之间被别的连接改了时，
// 两个连接加锁的顺序不同而死锁；按主键查找时只锁每一行所在的范围，按 VALUES 的顺序加锁。
func merge(table, cols, keys, values, set string) string {
	var on, src []string
	for k := range strings.SplitSeq(keys, ",") {
		k = strings.TrimSpace(k)
		on = append(on, "t."+k+" = s."+k)
	}
	for c := range strings.SplitSeq(cols, ",") {
		src = append(src, "s."+strings.TrimSpace(c))
	}
	q := "MERGE INTO " + table + " WITH (HOLDLOCK, FORCESEEK) AS t USING (VALUES " + values + ") AS s (" + cols + ") ON " +
		strings.Join(on, " AND ")
	if set != "" {
		q += " WHEN MATCHED THEN UPDATE SET " + set
	}
	return q + " WHEN NOT MATCHED THEN INSERT (" + cols + ") VALUES (" + strings.Join(src, ", ") + ");"
}

// mergeOracle 返回 Oracle 上插入或更新的语句，参数同 upsert，set 为空时已经存在的行不改。
// Oracle 的 MERGE 没有 HOLDLOCK：两个连接同时插入同一个主键时，后一个等前一个提交后报 ORA-00001。
// 所以把 MERGE 放进 PL/SQL 块，报这个错时再执行一次，这时能看到前一个提交的行；占位符在块里只出现一次，
// 再执行时参数不变。Oracle 23ai 之前没有多行的 VALUES，来源写成 SELECT ... FROM DUAL UNION ALL ...。
func mergeOracle(table, cols, keys, values, set string) string {
	names := splitList(cols)
	var src, on, ins []string
	for _, row := range splitRows(values) {
		vals := splitList(row)
		for i, v := range vals {
			vals[i] = v + " " + names[i]
		}
		src = append(src, "SELECT "+strings.Join(vals, ", ")+" FROM DUAL")
	}
	for _, k := range splitList(keys) {
		on = append(on, "t."+k+" = s."+k)
	}
	for _, c := range names {
		ins = append(ins, "s."+c)
	}
	q := "MERGE INTO " + table + " t USING (" + strings.Join(src, " UNION ALL ") + ") s ON (" + strings.Join(on, " AND ") + ")"
	if set != "" {
		q += " WHEN MATCHED THEN UPDATE SET " + set
	}
	q += " WHEN NOT MATCHED THEN INSERT (" + cols + ") VALUES (" + strings.Join(ins, ", ") + ")"
	return "BEGIN FOR i IN 1 .. 2 LOOP BEGIN " + q + "; EXIT; " +
		"EXCEPTION WHEN DUP_VAL_ON_INDEX THEN IF i = 2 THEN RAISE; END IF; END; END LOOP; END;"
}

// splitRows 把 values（如 (?, ?, 0), (?, ?, 0)）拆成每一行括号里的内容。values 由本包拼出来，
// 只有占位符和数字，括号不嵌套。
func splitRows(values string) []string {
	var rows []string
	start := -1
	for i := range len(values) {
		switch values[i] {
		case '(':
			start = i + 1
		case ')':
			rows = append(rows, values[start:i])
		}
	}
	return rows
}

// splitList 把逗号分隔的列表拆开，去掉每一项两边的空白。
func splitList(s string) []string {
	var out []string
	for v := range strings.SplitSeq(s, ",") {
		out = append(out, strings.TrimSpace(v))
	}
	return out
}

// lockRead 返回在事务里锁住读到的行要加的两段：hint 接在 FROM 的表名后面，suffix 接在 SELECT 最后。
// 加上后读最新提交的数据，并锁住读到的行直到事务结束。SQLite 的写事务独占整个库，不用加；
// SQL Server 用表提示 UPDLOCK，在 READ_COMMITTED_SNAPSHOT 打开时也读最新提交的行，不读旧版本。
func (d dialect) lockRead() (hint, suffix string) {
	switch d {
	case mysql, postgres, oracle:
		return "", " FOR UPDATE"
	case sqlserver:
		return " WITH (UPDLOCK, ROWLOCK)", ""
	}
	return "", ""
}

// limit 返回接在 ORDER BY 后面、限制返回行数的子句，行数是一个参数。SQL Server、Oracle 没有 LIMIT，
// 用 OFFSET ... FETCH，Oracle 要 12c 及以上。
func (d dialect) limit() string {
	if d == sqlserver || d == oracle {
		return " OFFSET 0 ROWS FETCH NEXT ? ROWS ONLY"
	}
	return " LIMIT ?"
}

// txOptions 返回开事务的参数。PostgreSQL 固定用 READ COMMITTED：在 REPEATABLE READ、SERIALIZABLE 下，
// 两个发送同时改同一个分区行时后提交的那个直接报错，而不是等前一个提交后接着改；
// 这里显式指定，不受服务器 default_transaction_isolation 的影响。其他数据库用连接的默认值：
// SQL Server、Oracle 的默认值就是 READ COMMITTED，没有改默认隔离级别的服务器设置。
func (d dialect) txOptions() []*sql.TxOptions {
	if d == postgres {
		return []*sql.TxOptions{{Isolation: sql.LevelReadCommitted}}
	}
	return nil
}

// timeSQL 返回查询数据库当前时间（Unix 微秒）的 SQL，用本机时钟的数据库返回空。
// MySQL 用 UTC_TIMESTAMP，不受连接的 time_zone 影响；PostgreSQL 用 clock_timestamp，
// 它是执行时的时间，now() 是事务开始的时间；SQL Server 用 SYSUTCDATETIME，DATEDIFF_BIG 要 2016 及以上；
// Oracle 用 SYSTIMESTAMP 转成 UTC，减去 1970 年得到一个间隔，再按天、时、分、秒换算成微秒。
func (d dialect) timeSQL() string {
	switch d {
	case mysql:
		return "SELECT TIMESTAMPDIFF(MICROSECOND, '1970-01-01 00:00:00', UTC_TIMESTAMP(6))"
	case postgres:
		return "SELECT CAST(EXTRACT(EPOCH FROM clock_timestamp()) * 1000000 AS BIGINT)"
	case sqlserver:
		return "SELECT DATEDIFF_BIG(MICROSECOND, CAST('1970-01-01' AS DATETIME2), SYSUTCDATETIME())"
	case oracle:
		return "SELECT EXTRACT(DAY FROM d) * 86400000000 + EXTRACT(HOUR FROM d) * 3600000000 + EXTRACT(MINUTE FROM d) * 60000000 + " +
			"TRUNC(EXTRACT(SECOND FROM d) * 1000000) FROM (SELECT SYS_EXTRACT_UTC(SYSTIMESTAMP) - TIMESTAMP '1970-01-01 00:00:00' d FROM DUAL)"
	}
	return ""
}

// hasTable 返回当前库里有没有表 table。gorm-oracle 的 HasTable 只查登录用户自己的表（USER_TABLES），
// 和 mmigrate 一样改查当前 schema；建表时表名不加引号，Oracle 存成大写。
func (d dialect) hasTable(db *gorm.DB, table string) (bool, error) {
	if d == oracle {
		var n int64
		err := db.Raw("SELECT COUNT(*) FROM ALL_TABLES WHERE OWNER = SYS_CONTEXT('USERENV', 'CURRENT_SCHEMA') AND TABLE_NAME = ?",
			strings.ToUpper(table)).Scan(&n).Error
		return n > 0, err
	}
	return db.Migrator().HasTable(table), nil
}

// literal 把名字（topic 名、消费组 ID）写成 SQL 里的字符串常量。名字已经通过 validateName，只有字母、数字、
// '.'、'_'、'-'，不需要转义；这里仍然把单引号写两遍，防止没校验过的名字拼进 SQL。SQL Server 的名字列是 NVARCHAR，
// 常量前面加 N，和列的类型一样才能直接走索引。
func (d dialect) literal(name string) string {
	s := "'" + strings.ReplaceAll(name, "'", "''") + "'"
	if d == sqlserver {
		return "N" + s
	}
	return s
}

// createTopicSQL 返回建 spec 这个 topic 的 SQL：给每个分区插入一行。topic 已经有分区行时什么都不插入，
// 哪怕分区数不一样。Oracle 的 SELECT 必须有 FROM。
func (d dialect) createTopicSQL(spec mqueue.TopicSpec) string {
	from := ""
	if d == oracle {
		from = " FROM DUAL"
	}
	name := d.literal(spec.Name)
	rows := make([]string, spec.Partitions)
	for p := range rows {
		rows[p] = "SELECT " + strconv.Itoa(p) + " AS part" + from
	}
	return "INSERT INTO mqueue_partitions (topic, part, next_offset) SELECT " + name + ", n.part, 0 FROM (" +
		strings.Join(rows, " UNION ALL ") + ") n WHERE NOT EXISTS (SELECT 1 FROM mqueue_partitions p WHERE p.topic = " + name + ")"
}

// initOffsetsSQL 返回给消费组 group 在 topics 的每个分区上定下起始位置的 SQL：earliest 是分区里还保留着的最早一条
// （分区是空的时是末尾），latest 是末尾，都在执行的那一刻算。已经有位置的分区不插入。
func (d dialect) initOffsetsSQL(group string, topics []string, reset mqueue.OffsetReset) string {
	pos := "p.next_offset"
	if reset != mqueue.OffsetLatest {
		pos = "COALESCE((SELECT MIN(r.msg_offset) FROM mqueue_records r WHERE r.topic = p.topic AND r.part = p.part), p.next_offset)"
	}
	names := make([]string, len(topics))
	for i, t := range topics {
		names[i] = d.literal(t)
	}
	g := d.literal(group)
	return "INSERT INTO mqueue_offsets (group_id, topic, part, next_offset) SELECT " + g + ", p.topic, p.part, " + pos +
		" FROM mqueue_partitions p WHERE p.topic IN (" + strings.Join(names, ", ") + ") AND NOT EXISTS (" +
		"SELECT 1 FROM mqueue_offsets o WHERE o.group_id = " + g + " AND o.topic = p.topic AND o.part = p.part)"
}

// checkSettings 检查要连上数据库才知道的设置，第一次用到这个库时执行。SQLite 的在打开连接时就查了，见 checkSQLite。
func (d dialect) checkSettings(db *gorm.DB) error {
	switch d {
	case mysql:
		return checkMySQL(db)
	case postgres:
		return checkPostgres(db)
	case sqlserver:
		return checkSQLServer(db)
	case oracle:
		return checkOracle(db)
	}
	return nil
}

// checkSQLite 检查 SQLite 的设置，它们都由 DSN 决定：WAL 让读不挡写；busy_timeout 让多个连接、多个进程写同一个文件时
// 排队等待而不是立即报错；synchronous=FULL 保证提交的事务在断电后也不丢，Send 返回 nil 时消息已经持久化。
// 读的是连接上实际生效的值，只读本地文件，不算连后端。
func checkSQLite(db *gorm.DB) error {
	var mode string
	if err := db.Raw("PRAGMA journal_mode").Scan(&mode).Error; err != nil {
		return err
	}
	if !strings.EqualFold(mode, "wal") {
		return fmt.Errorf("sqlite journal mode is %s, the queue needs wal: add _journal_mode=WAL to the dsn", mode)
	}
	var timeout int
	if err := db.Raw("PRAGMA busy_timeout").Scan(&timeout).Error; err != nil {
		return err
	}
	if timeout <= 0 {
		return errors.New("sqlite busy timeout is 0, the queue needs one: add _busy_timeout=5000 to the dsn")
	}
	var sync int
	if err := db.Raw("PRAGMA synchronous").Scan(&sync).Error; err != nil {
		return err
	}
	if sync < 2 { // 0 OFF、1 NORMAL、2 FULL、3 EXTRA
		return fmt.Errorf("sqlite synchronous is %d, the queue needs FULL (2) or EXTRA (3): add _synchronous=FULL to the dsn", sync)
	}
	return nil
}

// checkMySQL 检查 MySQL 的 sql_mode 是严格模式：非严格模式下超过列长度的消息会被截断后写入，只给一个警告；
// 严格模式下发送报错。MySQL 5.7 起默认就是严格模式。
func checkMySQL(db *gorm.DB) error {
	var mode string
	if err := db.Raw("SELECT @@SESSION.sql_mode").Scan(&mode).Error; err != nil {
		return err
	}
	for m := range strings.SplitSeq(mode, ",") {
		if m == "STRICT_TRANS_TABLES" || m == "STRICT_ALL_TABLES" {
			return nil
		}
	}
	return fmt.Errorf("mysql sql_mode %q is not strict, the queue needs STRICT_TRANS_TABLES so that a message too long is rejected instead of truncated: "+
		"set it on the server or add sql_mode=TRADITIONAL to the dsn", mode)
}

// checkPostgres 检查 PostgreSQL 的 synchronous_commit 不是 off：off 时提交不等 WAL 落盘就返回，
// 数据库崩溃后最近提交的事务可能丢失，Send 返回 nil 时消息不一定已经持久化。事务隔离级别不用检查，见 txOptions。
func checkPostgres(db *gorm.DB) error {
	var commit string
	if err := db.Raw("SELECT current_setting('synchronous_commit')").Scan(&commit).Error; err != nil {
		return err
	}
	if strings.EqualFold(commit, "off") {
		return errors.New("postgres synchronous_commit is off, the queue needs it on so that a sent message survives a crash: " +
			"set it on the server or add synchronous_commit=on to the dsn")
	}
	return nil
}

// checkSQLServer 检查 SQL Server 的设置：
//   - 库的 DELAYED_DURABILITY 不是 FORCED：FORCED 时提交不等日志落盘就返回，数据库崩溃后最近提交的事务可能丢失，
//     Send 返回 nil 时消息不一定已经持久化。ALLOWED 只对自己要求延迟的事务生效，队列不要求。
//   - 连接的 NOCOUNT 是关的：打开时语句不返回影响的行数，发送靠它判断分区在不在，删除旧消息靠它判断删完没有。
//     默认是关的，服务器的 user options 设了 512 时新连接默认打开。
func checkSQLServer(db *gorm.DB) error {
	var durability string
	if err := db.Raw("SELECT delayed_durability_desc FROM sys.databases WHERE database_id = DB_ID()").Scan(&durability).Error; err != nil {
		return err
	}
	if strings.EqualFold(durability, "FORCED") {
		return errors.New("sqlserver delayed durability is forced, the queue needs it disabled so that a sent message survives a crash: " +
			"run ALTER DATABASE ... SET DELAYED_DURABILITY = DISABLED")
	}
	var nocount int
	if err := db.Raw("SELECT @@OPTIONS & 512").Scan(&nocount).Error; err != nil {
		return err
	}
	if nocount != 0 {
		return errors.New("sqlserver nocount is on, the queue needs it off to know how many rows a statement changed: " +
			"remove 512 from the server's user options")
	}
	return nil
}

// oraTableNotFound 是 Oracle 的错误码 ORA-00942：表或视图不存在，没有查询权限时也报这个错。
const oraTableNotFound = 942

// checkOracle 检查 Oracle 会话的 COMMIT_WAIT 不是 NOWAIT：NOWAIT 时提交不等重做日志落盘就返回，数据库崩溃后
// 最近提交的事务可能丢失，Send 返回 nil 时消息不一定已经持久化。COMMIT_WAIT 从 V$PARAMETER 读，
// 它要 SELECT_CATALOG_ROLE 之类的权限，一般的应用账号没有，查不了时不检查；没有设置时是 WAIT。
// 查不了是常见情况，这条 SQL 不记日志，免得 mdb 的 SQL 日志记一条 error。
func checkOracle(db *gorm.DB) error {
	var wait string
	err := db.Session(&gorm.Session{Logger: logger.Discard}).
		Raw("SELECT NVL(value, 'WAIT') FROM v$parameter WHERE name = 'commit_wait'").Scan(&wait).Error
	var oe interface{ Code() int } // godror 的 *OraErr，不 import godror：它要 cgo
	if errors.As(err, &oe) && oe.Code() == oraTableNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if strings.EqualFold(wait, "NOWAIT") {
		return errors.New("oracle commit_wait is nowait, the queue needs commits to wait for the redo log so that a sent message survives a crash: " +
			"set COMMIT_WAIT to WAIT on the server and in the session")
	}
	return nil
}

// clockSyncInterval 是多久重新测量一次数据库时钟和本机时钟的差。
const clockSyncInterval = 30 * time.Second

// clock 是消息的写入时间、成员和分区锁的过期时间用的时钟。各进程靠过期时间判断别的成员是不是挂了、锁能不能抢，
// 所以要用同一个时钟：SQLite 只在一台机器上，直接用本机时钟；其他数据库上可能有多台机器的进程连同一个库，
// 各机器的时钟有偏差，统一用数据库的时钟：每隔 clockSyncInterval 查一次数据库的时间，记下它和本机时钟的差，
// 平时用本机时钟加上这个差。
type clock struct {
	query string // 查数据库当前 Unix 微秒的 SQL，空表示用本机时钟

	mu     sync.Mutex
	offset time.Duration // 数据库时钟减本机时钟
	synced time.Time     // 上次测量完的本机时间，零值表示还没测过
}

// now 返回数据库时钟的当前时间。
func (k *clock) now() time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	return time.Now().Add(k.offset)
}

// sync 还没测过或距上次测量超过 clockSyncInterval 时，重新测量数据库时钟和本机时钟的差，网络往返的时间按去、回各一半算。
func (k *clock) sync(ctx context.Context, db *gorm.DB) error {
	if k.query == "" {
		return nil
	}
	k.mu.Lock()
	due := k.synced.IsZero() || time.Since(k.synced) >= clockSyncInterval
	k.mu.Unlock()
	if !due {
		return nil
	}
	start := time.Now()
	var micros int64
	if err := db.WithContext(ctx).Raw(k.query).Scan(&micros).Error; err != nil {
		return fmt.Errorf("read database time: %w", err)
	}
	end := time.Now()
	local := start.Add(end.Sub(start) / 2)
	k.mu.Lock()
	defer k.mu.Unlock()
	k.offset = time.UnixMicro(micros).Sub(local) // UnixMicro 没有单调时钟读数，按墙上时间相减
	k.synced = end
	return nil
}
