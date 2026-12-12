// Package tenantdb 把租户映射到它的租户库，在租户库上执行数据库操作，各模块共用。
//
// 每个租户一个库，库名是 tenant_<租户 ID>，登记在配置 database.business 的某个连接的 db_names 里
// （运行时开通的用 a.DB.AddDatabase 登记）。映射不做任何转换：租户 ID 只能是小写字母、数字、下划线，
// 其他 ID 当作不存在的租户，这样两个不同的租户 ID 不会映射到同一个库。
//
// 以后改成按 default 库里的租户表映射（比如不同租户在不同的连接上、库名不按规则取）时只改本包，各模块不用改。
// 模块的数据层只依赖 Use 这一个方法，样板模块 article 的 data 包里定义了对应的接口。
package tenantdb

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mtenant"
)

const (
	// Group 是租户库所在的数据库分组，配置里的 database.business。
	Group = "business"
	// prefix 是租户库名的前缀。
	prefix = "tenant_"
	// maxNameLen 是库名的最大长度，和 MySQL 的上限、mdb 对库名的限制一致。
	maxNameLen = 64
)

// ErrUnknownTenant 表示 ctx 里没有租户 ID，或者这个租户没有登记租户库。调用方用 errors.Is 判断，
// HTTP 入口响应 400，命令行提示租户不存在，消费者当作重试也不会成功的错误。
var ErrUnknownTenant = errors.New("tenantdb: unknown tenant")

// Database 返回租户 id 的库名 tenant_<id>。id 不是只由小写字母、数字、下划线组成，或者库名超过 64 个字符时
// 返回 ErrUnknownTenant。只检查名字，不检查库是否登记。
func Database(id string) (string, error) {
	name := prefix + id
	if id == "" || len(name) > maxNameLen {
		return "", fmt.Errorf("%w %q", ErrUnknownTenant, id)
	}
	for i := range len(id) {
		switch c := id[i]; {
		case 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '_':
		default:
			return "", fmt.Errorf("%w %q", ErrUnknownTenant, id)
		}
	}
	return name, nil
}

// DB 在 ctx 里的租户的库上执行数据库操作。
type DB struct {
	dbs *mdb.Manager
}

// New 返回用 dbs 切换租户库的 DB，模块里 dbs 是 a.DB。
func New(dbs *mdb.Manager) *DB {
	return &DB{dbs: dbs}
}

// Use 取 ctx 里的租户 ID（mtenant.IDFromContext，HTTP 请求由租户中间件放进去，消息处理时由 mqueue 放回），
// 在它的租户库上调用 fn（mdb.Manager.Use）。ctx 里没有租户 ID、租户 ID 不合规、租户库没有登记时
// 返回包装 ErrUnknownTenant 的错误，不调用 fn；fn 返回的错误原样返回。
//
// 回调里的规矩同 mdb.Manager.Use：只用 tx，不要把 tx 带出回调，不要在回调里再调用 Use，不要做慢操作（如调用外部服务、
// 读写缓存）；往下传 ctx 时用 tx.Statement.Context。ctx 要带截止时间。
func (d *DB) Use(ctx context.Context, fn func(tx *gorm.DB) error) error {
	id, ok := mtenant.IDFromContext(ctx)
	if !ok {
		return fmt.Errorf("%w: no tenant id in context", ErrUnknownTenant)
	}
	name, err := Database(id)
	if err != nil {
		return err
	}
	err = d.dbs.Use(ctx, Group, name, fn)
	if errors.Is(err, mdb.ErrDatabaseNotFound) {
		return fmt.Errorf("%w %q: %w", ErrUnknownTenant, id, err)
	}
	return err
}
