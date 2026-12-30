package sqlserver

import (
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"

	mssql "github.com/microsoft/go-mssqldb"
	gormsqlserver "gorm.io/driver/sqlserver"
	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// dialector 是 gorm 的 SQL Server 方言，换掉插入（见 create）和建立连接的方式（见 conn）。
type dialector struct {
	*gormsqlserver.Dialector
}

// Initialize 用 connector 建连接池，初始化 gorm 的方言，再把插入换成 create。
func (d dialector) Initialize(db *gorm.DB) error {
	c, err := mssql.NewConnector(d.DSN)
	if err != nil {
		return err
	}
	d.Conn = sql.OpenDB(connector{c})
	if err := d.Dialector.Initialize(db); err != nil {
		return err
	}
	return db.Callback().Create().Replace("gorm:create", create)
}

// triggerConflict 是错误码 334：目标表上有启用的触发器，语句里的 OUTPUT 又没有写 INTO。
const triggerConflict = 334

// xactAbortGuard 在 XACT_ABORT 打开时报错，不执行后面的语句：这时前一次的错误已经让整个事务回滚，
// 再插入会落在事务外面，马上提交。这个选项默认关闭，@@OPTIONS 的 16384 是它的标志位。
const xactAbortGuard = "IF @@OPTIONS & 16384 <> 0 THROW 50000, 'cannot insert into a table with triggers while XACT_ABORT is ON', 1;"

// outputClause 匹配 gorm 的方言和 buildMerge 写的 OUTPUT 子句，列名用双引号包裹，里面的双引号写成两个。
var outputClause = regexp.MustCompile(` OUTPUT (INSERTED\."(?:[^"]|"")+"(?:, ?INSERTED\."(?:[^"]|"")+")*)`)

// create 执行插入，表上有触发器时换一种写法再执行一次。
//
// 取回自增 ID 等数据库生成的列要用 OUTPUT，而 SQL Server 不允许对有触发器的表直接返回结果。
// 这个错误在编译语句时报，什么都没有执行，事务也还能用（除非打开了 XACT_ABORT，见 xactAbortGuard）。没有触发器的表只执行一次，不受影响。
func create(db *gorm.DB) {
	insert(db)
	var sqlErr mssql.Error
	if !errors.As(db.Error, &sqlErr) || sqlErr.Number != triggerConflict {
		return
	}
	stmt := db.Statement
	query, ok := outputIntoTable(stmt.SQL.String(), stmt.Quote(clause.Table{Name: clause.CurrentTable}))
	if !ok {
		return
	}
	db.Error = nil
	stmt.SQL.Reset()
	stmt.SQL.WriteString(query)
	execCreate(db, true)
}

// outputIntoTable 让 query 的 OUTPUT 先写进临时表，再从临时表按顺序返回。query 里没有 OUTPUT 时返回 false。
//
// 临时表的列类型取自 table 本身，和模型怎么声明无关。UNION ALL 去掉自增属性，这样才能写入自增列的值。
func outputIntoTable(query, table string) (string, bool) {
	loc := outputClause.FindStringSubmatchIndex(query)
	if loc == nil {
		return "", false
	}
	columns := strings.ReplaceAll(query[loc[2]:loc[3]], "INSERTED.", "")
	source := "SELECT " + columns + " FROM " + table
	return xactAbortGuard + "SELECT TOP (0) IDENTITY(INT,1,1) AS drugox_row, * INTO #drugox_inserted FROM (" + source + " UNION ALL " + source + ") AS t;" +
		query[:loc[1]] + " INTO #drugox_inserted (" + columns + ")" + query[loc[1]:] +
		"SELECT " + columns + " FROM #drugox_inserted ORDER BY drugox_row;DROP TABLE #drugox_inserted;", true
}

// insert 执行插入。clause.OnConflict 的 Columns 不是主键时按这些列判断冲突，和其他数据库一样；其他插入交给 gorm 的方言。
//
// gorm 的方言不看 Columns，只按主键判断冲突；主键自增时插入的值里没有主键，它就当成没写 OnConflict，
// 撞上别的唯一索引时返回错误，而不是什么都不做。
func insert(db *gorm.DB) {
	stmt := db.Statement
	on, ok := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	if db.Error != nil || !ok || len(on.Columns) == 0 || len(on.Where.Exprs)+len(on.TargetWhere.Exprs) > 0 ||
		stmt.Schema == nil || isPrimaryKey(stmt.Schema, on.Columns) || stmt.SQL.Len() > 0 {
		gormsqlserver.Create(db)
		return
	}

	values := callbacks.ConvertToCreateValues(stmt)
	if db.Error != nil {
		return
	}
	on = stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict) // UpdateAll 在上一步换成了要更新的列
	if !slices.ContainsFunc(on.Columns, func(c clause.Column) bool { return !hasColumn(values, c.Name) }) {
		execCreate(db, buildMerge(stmt, on, values))
		return
	}
	// 要判断的列不在插入的值里（如用 Omit 去掉了），没法判断冲突。gorm 的方言会再转换一次，UpdateAll 不能再展开一遍
	on.UpdateAll = false
	stmt.AddClause(on)
	gormsqlserver.Create(db)
}

// isPrimaryKey 报告 columns 是不是正好是表的主键。
func isPrimaryKey(s *schema.Schema, columns []clause.Column) bool {
	return len(columns) == len(s.PrimaryFields) && !slices.ContainsFunc(columns, func(c clause.Column) bool {
		return !slices.ContainsFunc(s.PrimaryFields, func(f *schema.Field) bool { return f.DBName == c.Name })
	})
}

// hasColumn 报告插入的值里有没有列 name。
func hasColumn(values clause.Values, name string) bool {
	return slices.ContainsFunc(values.Columns, func(c clause.Column) bool { return c.Name == name })
}

// buildMerge 在 stmt 里写一条 MERGE：on.Columns 都相等的行已经存在时更新 on.DoUpdates（没有时什么都不做），不存在时插入。
// 返回语句是不是用 OUTPUT 返回数据库生成的列（如自增 ID）。
//
// HOLDLOCK 让同时插入同一个值的事务排队：没有它，两个事务都会认为行不存在，后插入的那个撞上唯一索引。
func buildMerge(stmt *gorm.Statement, on clause.OnConflict, values clause.Values) (output bool) {
	table := clause.Table{Name: clause.CurrentTable}
	id := stmt.Schema.PrioritizedPrimaryField
	withID := id != nil && id.AutoIncrement && hasColumn(values, id.DBName) // 自己指定了自增 ID
	if withID {
		stmt.WriteString("SET IDENTITY_INSERT ")
		stmt.WriteQuoted(table)
		stmt.WriteString(" ON;")
	}

	stmt.WriteString("MERGE INTO ")
	stmt.WriteQuoted(table)
	stmt.WriteString(" WITH (HOLDLOCK) USING (VALUES ")
	for i, row := range values.Values {
		if i > 0 {
			stmt.WriteByte(',')
		}
		stmt.WriteByte('(')
		stmt.AddVar(stmt, row...)
		stmt.WriteByte(')')
	}
	stmt.WriteString(") AS excluded (")
	writeColumns(stmt, "", values.Columns)
	stmt.WriteString(") ON ")
	for i, c := range on.Columns {
		if i > 0 {
			stmt.WriteString(" AND ")
		}
		stmt.WriteQuoted(clause.Column{Table: clause.CurrentTable, Name: c.Name})
		stmt.WriteByte('=')
		stmt.WriteQuoted(clause.Column{Table: "excluded", Name: c.Name})
	}
	if len(on.DoUpdates) > 0 {
		stmt.WriteString(" WHEN MATCHED THEN UPDATE SET ")
		on.DoUpdates.Build(stmt)
	}
	stmt.WriteString(" WHEN NOT MATCHED THEN INSERT (")
	writeColumns(stmt, "", values.Columns)
	stmt.WriteString(") VALUES (")
	writeColumns(stmt, "excluded", values.Columns)
	stmt.WriteByte(')')

	// 一次插入多行时不取回生成的列：MERGE 返回的行不保证按插入的顺序，对不上是哪一行
	if len(values.Values) == 1 {
		for _, f := range stmt.Schema.FieldsWithDefaultDBValue {
			if !f.Readable {
				continue
			}
			if output {
				stmt.WriteByte(',')
			} else {
				stmt.WriteString(" OUTPUT ")
			}
			stmt.WriteString("INSERTED.")
			stmt.WriteQuoted(f.DBName)
			output = true
		}
	}
	stmt.WriteByte(';')

	if withID {
		stmt.WriteString("SET IDENTITY_INSERT ")
		stmt.WriteQuoted(table)
		stmt.WriteString(" OFF;")
	}
	return output
}

// writeColumns 写出用逗号隔开的列名，table 不为空时每列前面加上表名。
func writeColumns(stmt *gorm.Statement, table string, columns []clause.Column) {
	for i, c := range columns {
		if i > 0 {
			stmt.WriteByte(',')
		}
		stmt.WriteQuoted(clause.Column{Table: table, Name: c.Name})
	}
}

// execCreate 执行 stmt 里写好的插入，设置影响的行数；output 为 true 时把返回的列写回插入的结构体。
func execCreate(db *gorm.DB, output bool) {
	if db.DryRun || db.Error != nil {
		return
	}
	stmt := db.Statement
	if output {
		rows, err := stmt.ConnPool.QueryContext(stmt.Context, stmt.SQL.String(), stmt.Vars...)
		if db.AddError(err) != nil {
			return
		}
		defer func() { _ = db.AddError(rows.Close()) }()
		gorm.Scan(rows, db, gorm.ScanUpdate|gorm.ScanOnConflictDoNothing) // 同 gorm 的方言
	} else {
		result, err := stmt.ConnPool.ExecContext(stmt.Context, stmt.SQL.String(), stmt.Vars...)
		if db.AddError(err) != nil {
			return
		}
		db.RowsAffected, _ = result.RowsAffected()
	}
	if stmt.Result != nil {
		stmt.Result.RowsAffected = db.RowsAffected
	}
}
