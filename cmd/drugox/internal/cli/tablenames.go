package cli

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/qq1060656096/drugox/mlang"
)

// reservedTableWords 是各种数据库里不能直接用作表名的词，键是 .drugox.yaml 的 db。生成的建表语句和查询里表名都不加引号
// （Oracle 加了引号就区分大小写），撞上这些词时建表失败。
//
// 名单是在 MySQL 9.7、PostgreSQL 17、SQL Server 2022、Oracle Free 23 和 go-sqlite3 内置的 SQLite 上，拿各家的关键字
// 逐个执行 CREATE TABLE <词> 试出来的，只留能当表名写进来的词（见 moduleNameRe）。不只留复数：--plural 能指定任意的词。
var reservedTableWords = map[string]string{
	"mysql": "accessible add all alter analyze and as asc asensitive before between bigint binary blob both by call cascade " +
		"case change char character check collate column condition constraint continue convert create cross cube " +
		"cume_dist current_date current_time current_timestamp current_user cursor database databases day_hour " +
		"day_microsecond day_minute day_second dec decimal declare default delayed delete dense_rank desc describe " +
		"deterministic distinct distinctrow div double drop dual each else elseif empty enclosed escaped except exists " +
		"exit explain external false fetch first_value float float4 float8 for force foreign from fulltext function " +
		"generated get grant group grouping groups having high_priority hour_microsecond hour_minute hour_second if " +
		"ignore in index infile inner inout insensitive insert int int1 int2 int3 int4 int8 integer intersect interval " +
		"into io_after_gtids io_before_gtids is iterate join json_table key keys kill lag last_value lateral lead " +
		"leading leave left library like limit linear lines load localtime localtimestamp lock long longblob longtext " +
		"loop low_priority match maxvalue mediumblob mediumint mediumtext middleint minute_microsecond minute_second " +
		"mod modifies natural no_write_to_binlog not nth_value ntile null numeric of on optimize optimizer_costs option " +
		"optionally or order out outer outfile over partition percent_rank precision primary procedure purge qualify " +
		"range rank read read_write reads real recursive references regexp release rename repeat replace require " +
		"resignal restrict return revoke right rlike row row_number rows schema schemas second_microsecond select " +
		"sensitive separator set show signal smallint spatial specific sql sql_big_result sql_calc_found_rows " +
		"sql_small_result sqlexception sqlstate sqlwarning ssl starting stored straight_join system table tablesample " +
		"terminated then tinyblob tinyint tinytext to trailing trigger true undo union unique unlock unsigned update " +
		"usage use using utc_date utc_time utc_timestamp values varbinary varchar varcharacter varying virtual when " +
		"where while window with write xor year_month zerofill",
	"oracle": "access add all alter and any as asc audit between by char check cluster column comment compress connect create " +
		"current date decimal default delete desc distinct drop else except exclusive exists file float for from grant " +
		"group having identified immediate in increment index initial insert integer intersect into is level like lock " +
		"long maxextents minus mlslabel mode modify noaudit nocompress not nowait null number of offline on online " +
		"option or order pctfree prior public raw rename resource revoke row rowid rownum rows select session set share " +
		"size smallint start successful synonym sysdate table then to trigger uid union unique update user validate " +
		"values varchar varchar2 view whenever where with",
	"postgres": "all analyse analyze and any array as asc asymmetric authorization binary both case cast check collate " +
		"collation column concurrently constraint create cross current_catalog current_date current_role current_schema " +
		"current_time current_timestamp current_user default deferrable desc distinct do else end except false fetch " +
		"for foreign freeze from full grant group having ilike in initially inner intersect into is isnull join lateral " +
		"leading left like limit localtime localtimestamp natural not notnull null offset on only or order outer " +
		"overlaps placing primary references returning right select session_user similar some symmetric system_user " +
		"table tablesample then to trailing true union unique user using variadic verbose when where window with",
	"sqlite": "add all alter and as autoincrement between case check collate commit constraint create default deferrable " +
		"delete distinct drop else escape except exists foreign from group having if in index insert intersect into is " +
		"isnull join limit not nothing notnull null on or order primary references returning select set table then to " +
		"transaction union unique update using values when where",
	"sqlserver": "add all alter and any as asc authorization backup begin between break browse bulk by cascade case check " +
		"checkpoint close clustered coalesce collate column commit compute constraint contains containstable continue " +
		"convert create cross current current_date current_time current_timestamp current_user cursor database dbcc " +
		"deallocate declare default delete deny desc distinct distributed double drop else end errlvl escape except " +
		"exec execute exists exit external fetch file fillfactor for foreign freetext freetexttable from full function " +
		"goto grant group having holdlock identity identity_insert identitycol if in index inner insert intersect into " +
		"is join key kill left like lineno merge national nocheck nonclustered not null nullif of off offsets on open " +
		"opendatasource openquery openrowset openxml option or order outer over percent pivot plan primary print proc " +
		"procedure public raiserror read readtext reconfigure references replication restore restrict return revert " +
		"revoke right rollback rowcount rowguidcol rule save schema select semantickeyphrasetable " +
		"semanticsimilaritydetailstable semanticsimilaritytable session_user set setuser shutdown some statistics " +
		"system_user table tablesample textsize then to top tran transaction trigger truncate try_convert tsequal union " +
		"unique unpivot update updatetext use user values varying view waitfor when where while with writetext",
}

// checkTableName 检查表名 table 在数据库 db 里能不能直接用，见 reservedTableWords。
func checkTableName(ctx context.Context, db, table string) error {
	if !slices.Contains(strings.Fields(reservedTableWords[db]), table) {
		return nil
	}
	return errors.New(mlang.T(ctx, `the table would be named "{{.Table}}", which is a reserved word in {{.DB}}; choose another name, or name the table and the routes with --plural`,
		map[string]any{"Table": table, "DB": dbNames[db]}))
}
