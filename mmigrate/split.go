package mmigrate

import (
	"fmt"
	"strings"
)

// 写在注释里的指令，单独占一行，如 -- +mmigrate StatementBegin。
const (
	directivePrefix = "+mmigrate"
	// directiveBegin、directiveEnd 之间的行作为一条语句原样发送，用于存储过程、触发器、函数等本身带分号的语句。
	directiveBegin = "StatementBegin"
	directiveEnd   = "StatementEnd"
	// directiveNoTransaction 让能用事务的数据库也不把这个文件放进事务，
	// 用于不能在事务里执行的语句，如 PostgreSQL 的 CREATE INDEX CONCURRENTLY。
	directiveNoTransaction = "NoTransaction"
)

// script 是一个迁移文件拆好的内容。
type script struct {
	statements    []string
	noTransaction bool
}

// parseSQL 把迁移文件内容 src 按行拆成逐条执行的语句：
//
//   - 一行去掉行尾的 -- 注释后以分号结尾，一条语句就到这一行结束，语句结尾的分号去掉（Oracle 不接受）。
//     不看分号是不是在字符串里，所以一行只写一条语句，本身带分号的语句要用 StatementBegin/End 标出整块。
//   - 语句外面的空行和 -- 注释行跳过；最后一条语句可以不写分号。
//   - -- +mmigrate StatementBegin 和 -- +mmigrate StatementEnd 之间的行作为一条语句原样发送（只去掉首尾空白）。
//   - -- +mmigrate NoTransaction 让这个文件不放进事务。
//
// 指令写错（嵌套、有 Begin 没有 End、写在语句中间、不认识）时返回错误，错误里带行号。
func parseSQL(src string) (script, error) {
	var (
		out        script
		cur        strings.Builder // 当前语句
		blockStart int             // StatementBegin 所在的行，0 表示不在块里
	)
	flush := func() {
		if stmt := strings.TrimSpace(cur.String()); stmt != "" {
			out.statements = append(out.statements, stmt)
		}
		cur.Reset()
	}
	for i, line := range strings.Split(src, "\n") {
		n, trimmed := i+1, strings.TrimSpace(line)
		if name, ok := directive(trimmed); ok {
			switch {
			case blockStart > 0 && name != directiveEnd:
				return script{}, fmt.Errorf("line %d: %s %s inside the block started at line %d", n, directivePrefix, name, blockStart)
			case name == directiveBegin && cur.Len() > 0:
				return script{}, fmt.Errorf("line %d: %s %s inside a statement, end the statement with a semicolon first", n, directivePrefix, name)
			case name == directiveBegin:
				blockStart = n
			case name == directiveEnd && blockStart == 0:
				return script{}, fmt.Errorf("line %d: %s %s without %s", n, directivePrefix, name, directiveBegin)
			case name == directiveEnd:
				flush()
				blockStart = 0
			case name == directiveNoTransaction:
				out.noTransaction = true
			default:
				return script{}, fmt.Errorf("line %d: unknown directive %q", n, directivePrefix+" "+name)
			}
			continue
		}
		switch code, end := endsStatement(line); {
		case blockStart > 0:
			cur.WriteString(line + "\n")
		case cur.Len() == 0 && (trimmed == "" || strings.HasPrefix(trimmed, "--")):
			// 语句外面的空行和注释行
		case end:
			cur.WriteString(code)
			flush()
		default:
			cur.WriteString(line + "\n")
		}
	}
	if blockStart > 0 {
		return script{}, fmt.Errorf("line %d: %s %s without %s", blockStart, directivePrefix, directiveBegin, directiveEnd)
	}
	flush() // 最后一条语句可以不写分号
	return out, nil
}

// directive 判断去掉首尾空白的一行 line 是不是指令行，是时返回指令名（可能是不认识的名字）。
func directive(line string) (name string, ok bool) {
	rest, ok := strings.CutPrefix(line, "--")
	if !ok {
		return "", false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 || fields[0] != directivePrefix {
		return "", false
	}
	return strings.Join(fields[1:], " "), true
}

// endsStatement 判断 line 是否结束一条语句：去掉行尾的 -- 注释后以分号结尾，是时返回分号前面的内容。
// 行首或空白后面的 -- 才算注释开始，和 goose 一样。
func endsStatement(line string) (code string, ok bool) {
	code = line
	for i := 0; i+1 < len(line); i++ {
		if line[i] == '-' && line[i+1] == '-' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
			code = line[:i]
			break
		}
	}
	return strings.CutSuffix(strings.TrimRight(code, " \t\r"), ";")
}
