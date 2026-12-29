package oracle

import "github.com/godror/godror"

// MigrationArgs 返回执行迁移语句时要多带的参数，mmigrate 执行迁移文件里的语句时用它，业务 SQL 不带。
//
// 存储过程、触发器、包编译失败时，Oracle 只返回警告 ORA-24344，对象照样建出来，但是不能用；godror 默认忽略这个警告，
// 迁移会被当成执行成功。带上 WarningAsError 后它是错误。
func (dialector) MigrationArgs() []any { return []any{godror.WarningAsError()} }
