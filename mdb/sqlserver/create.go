package sqlserver

import (
	"slices"

	gormsqlserver "gorm.io/driver/sqlserver"
	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// dialector 是 gorm 的 SQL Server 方言，只换掉插入：见 create。
type dialector struct {
	*gormsqlserver.Dialector
}

// Initialize 初始化 gorm 的方言，再把插入换成 create。
func (d dialector) Initialize(db *gorm.DB) error {
	if err := d.Dialector.Initialize(db); err != nil {
		return err
	}
	return db.Callback().Create().Replace("gorm:create", create)
}

// create 执行插入。clause.OnConflict 的 Columns 不是主键时按这些列判断冲突，和其他数据库一样；其他插入交给 gorm 的方言。
//
// gorm 的方言不看 Columns，只按主键判断冲突；主键自增时插入的值里没有主键，它就当成没写 OnConflict，
// 撞上别的唯一索引时返回错误，而不是什么都不做。
func create(db *gorm.DB) {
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
		gorm.Scan(rows, db, gorm.ScanUpdate)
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
