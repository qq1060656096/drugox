package sqlserver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// book 是测试插入用的表，isbn 上有唯一索引。
type book struct {
	ID    uint64
	ISBN  string
	Title string
}

// TestDialector 验证 Dialector 带着原 DSN，创建时不连接数据库。
func TestDialector(t *testing.T) {
	const dsn = "sqlserver://sa:secret@db.example.com:1433?database=shop"
	d := Driver{}.Dialector(t.Context(), dsn)
	assert.Equal(t, "sqlserver", d.Name())
	assert.Equal(t, dsn, d.(dialector).DSN)
	assert.Implements(t, (*gorm.SavePointerDialectorInterface)(nil), d)
	assert.Implements(t, (*gorm.ErrorTranslator)(nil), d)
}

// TestCreateSQL 验证各种 OnConflict 生成的插入语句，不连数据库。
func TestCreateSQL(t *testing.T) {
	db, err := gorm.Open(Driver{}.Dialector(t.Context(), "sqlserver://sa:secret@127.0.0.1:1433"), &gorm.Config{DryRun: true, SkipDefaultTransaction: true, DisableAutomaticPing: true})
	require.NoError(t, err)
	isbn := []clause.Column{{Name: "isbn"}}
	const insert = `INSERT INTO "books" ("isbn","title") OUTPUT INSERTED."id" VALUES (@p1,@p2);`
	tests := []struct {
		name string
		on   *clause.OnConflict
		omit string // 不插入的列
		dest any
		want string
	}{
		{name: "no conflict clause", dest: &book{ISBN: "1", Title: "a"}, want: insert},
		{name: "do nothing without columns is left to gorm", on: &clause.OnConflict{DoNothing: true}, dest: &book{ISBN: "1", Title: "a"}, want: insert},
		{
			name: "do nothing", on: &clause.OnConflict{Columns: isbn, DoNothing: true}, dest: &book{ISBN: "1", Title: "a"},
			want: `MERGE INTO "books" WITH (HOLDLOCK) USING (VALUES (@p1,@p2)) AS excluded ("isbn","title") ON "books"."isbn"="excluded"."isbn"` +
				` WHEN NOT MATCHED THEN INSERT ("isbn","title") VALUES ("excluded"."isbn","excluded"."title") OUTPUT INSERTED."id";`,
		},
		{
			name: "several columns", on: &clause.OnConflict{Columns: []clause.Column{{Name: "isbn"}, {Name: "title"}}, DoNothing: true}, dest: &book{ISBN: "1", Title: "a"},
			want: `MERGE INTO "books" WITH (HOLDLOCK) USING (VALUES (@p1,@p2)) AS excluded ("isbn","title") ON "books"."isbn"="excluded"."isbn" AND "books"."title"="excluded"."title"` +
				` WHEN NOT MATCHED THEN INSERT ("isbn","title") VALUES ("excluded"."isbn","excluded"."title") OUTPUT INSERTED."id";`,
		},
		{
			name: "do updates", on: &clause.OnConflict{Columns: isbn, DoUpdates: clause.AssignmentColumns([]string{"title"})}, dest: &book{ISBN: "1", Title: "a"},
			want: `MERGE INTO "books" WITH (HOLDLOCK) USING (VALUES (@p1,@p2)) AS excluded ("isbn","title") ON "books"."isbn"="excluded"."isbn"` +
				` WHEN MATCHED THEN UPDATE SET "title"="excluded"."title"` +
				` WHEN NOT MATCHED THEN INSERT ("isbn","title") VALUES ("excluded"."isbn","excluded"."title") OUTPUT INSERTED."id";`,
		},
		{
			name: "several rows do not return ids", on: &clause.OnConflict{Columns: isbn, DoNothing: true}, dest: &[]book{{ISBN: "1", Title: "a"}, {ISBN: "2", Title: "b"}},
			want: `MERGE INTO "books" WITH (HOLDLOCK) USING (VALUES (@p1,@p2),(@p3,@p4)) AS excluded ("isbn","title") ON "books"."isbn"="excluded"."isbn"` +
				` WHEN NOT MATCHED THEN INSERT ("isbn","title") VALUES ("excluded"."isbn","excluded"."title");`,
		},
		{
			name: "given id", on: &clause.OnConflict{Columns: isbn, DoNothing: true}, dest: &book{ID: 7, ISBN: "1", Title: "a"},
			want: `SET IDENTITY_INSERT "books" ON;MERGE INTO "books" WITH (HOLDLOCK) USING (VALUES (@p1,@p2,@p3)) AS excluded ("isbn","title","id") ON "books"."isbn"="excluded"."isbn"` +
				` WHEN NOT MATCHED THEN INSERT ("isbn","title","id") VALUES ("excluded"."isbn","excluded"."title","excluded"."id") OUTPUT INSERTED."id";SET IDENTITY_INSERT "books" OFF;`,
		},
		{
			name: "primary key is left to gorm", on: &clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"title"})}, dest: &book{ID: 7, ISBN: "1", Title: "a"},
			want: `MERGE INTO "books" USING (VALUES(@p1,@p2,@p3)) AS excluded ("isbn","title","id") ON "books"."id" = "excluded"."id"` +
				` WHEN MATCHED THEN UPDATE SET "title"="excluded"."title"` +
				` WHEN NOT MATCHED THEN INSERT ("isbn","title") VALUES ("excluded"."isbn","excluded"."title") OUTPUT INSERTED."id";`,
		},
		{name: "primary key is not given", on: &clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, UpdateAll: true}, dest: &book{ISBN: "1", Title: "a"}, want: insert},
		{
			name: "conflict column is not inserted", on: &clause.OnConflict{Columns: isbn, UpdateAll: true}, omit: "isbn", dest: &book{Title: "a"},
			want: `INSERT INTO "books" ("title") OUTPUT INSERTED."id" VALUES (@p1);`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx := db.Session(&gorm.Session{})
			if tt.on != nil {
				tx = tx.Clauses(*tt.on)
			}
			if tt.omit != "" {
				tx = tx.Omit(tt.omit)
			}
			tx = tx.Create(tt.dest)
			require.NoError(t, tx.Error)
			assert.Equal(t, tt.want, tx.Statement.SQL.String())
		})
	}
}

// TestOutputIntoTable 验证表上有触发器时换用的语句，不连数据库。
func TestOutputIntoTable(t *testing.T) {
	tests := []struct {
		name, query, columns string
		before, after        string // OUTPUT 子句前后的部分
	}{
		{
			name: "insert", query: `INSERT INTO "books" ("isbn") OUTPUT INSERTED."id" VALUES (@p1),(@p2);`,
			columns: `"id"`, before: `INSERT INTO "books" ("isbn") OUTPUT INSERTED."id"`, after: ` VALUES (@p1),(@p2);`,
		},
		{
			name: "several columns", query: `INSERT INTO "books" ("isbn") OUTPUT INSERTED."id", INSERTED."a""b" VALUES (@p1);`,
			columns: `"id", "a""b"`, before: `INSERT INTO "books" ("isbn") OUTPUT INSERTED."id", INSERTED."a""b"`, after: ` VALUES (@p1);`,
		},
		{
			name: "merge", query: `SET IDENTITY_INSERT "books" ON;MERGE INTO "books" ... OUTPUT INSERTED."id",INSERTED."no";SET IDENTITY_INSERT "books" OFF;`,
			columns: `"id","no"`, before: `SET IDENTITY_INSERT "books" ON;MERGE INTO "books" ... OUTPUT INSERTED."id",INSERTED."no"`, after: `;SET IDENTITY_INSERT "books" OFF;`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := outputIntoTable(tt.query, `"books"`)
			require.True(t, ok)
			assert.Equal(t, xactAbortGuard+
				`SELECT TOP (0) IDENTITY(INT,1,1) AS drugox_row, * INTO #drugox_inserted FROM (SELECT `+tt.columns+` FROM "books" UNION ALL SELECT `+tt.columns+` FROM "books") AS t;`+
				tt.before+` INTO #drugox_inserted (`+tt.columns+`)`+tt.after+
				`SELECT `+tt.columns+` FROM #drugox_inserted ORDER BY drugox_row;DROP TABLE #drugox_inserted;`, got)
		})
	}
	_, ok := outputIntoTable(`INSERT INTO "books" ("isbn") VALUES (@p1);`, `"books"`)
	assert.False(t, ok)
}
