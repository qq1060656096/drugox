package idb

import (
	"fmt"
	"slices"

	"github.com/qq1060656096/drugox/mdb"
)

// Databases 返回 dbs 的配置里的业务库名，排好序：business 分组里登记的库（db_names），
// 以及没有登记库的连接的名字（每个业务库一个连接，如 SQLite）。登记业务库、给新租户分业务库时用它，
// 只有这些库本进程才连得上。没配 business 分组时返回包装 mdb.ErrGroupNotFound 的错误。
func Databases(dbs *mdb.Manager) ([]string, error) {
	targets, err := dbs.Targets(BusinessGroup)
	if err != nil {
		return nil, fmt.Errorf("idb: %w", err)
	}
	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = databaseName(t)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// databaseName 返回 t 的业务库名：登记的库是库名，没有登记库的连接是连接名。
func databaseName(t mdb.Target) string {
	if t.Database != "" {
		return t.Database
	}
	return t.Conn
}

// locate 在 business 分组里找业务库 name，先找叫这个名字的连接，再找登记了它的连接；
// 都没有时返回包装 ErrDatabaseNotConfigured 的错误。
//
// 登记了库的连接不按连接名找：池里的连接停在上一次切到的库上，直接用会读写到别的业务库。
func locate(dbs *mdb.Manager, name string) (mdb.Target, error) {
	if name == "" {
		return mdb.Target{}, fmt.Errorf("%w: empty name", ErrDatabaseNotConfigured)
	}
	targets, err := dbs.Targets(BusinessGroup)
	if err != nil {
		return mdb.Target{}, fmt.Errorf("%w: %q: %w", ErrDatabaseNotConfigured, name, err)
	}
	i := slices.IndexFunc(targets, func(t mdb.Target) bool { return t.Database == "" && t.Conn == name })
	if i < 0 {
		i = slices.IndexFunc(targets, func(t mdb.Target) bool { return t.Database == name })
	}
	if i < 0 {
		return mdb.Target{}, fmt.Errorf("%w: %q", ErrDatabaseNotConfigured, name)
	}
	return targets[i], nil
}
