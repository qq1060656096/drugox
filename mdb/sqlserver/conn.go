package sqlserver

import (
	"context"
	"database/sql/driver"
	"time"

	mssql "github.com/microsoft/go-mssqldb"
)

// idleCheckAfter 是连接空闲多久以后，再次使用前先检查它还能不能用，和 pgx 的默认值相同。
const idleCheckAfter = time.Second

// connector 建立 go-mssqldb 的连接，包装成 conn。
type connector struct {
	*mssql.Connector
}

func (c connector) Connect(ctx context.Context) (driver.Conn, error) {
	dc, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &conn{Conn: dc.(*mssql.Conn), idleSince: time.Now()}, nil
}

// conn 在空闲过一段时间的连接再次使用前检查它，坏了就让 database/sql 换一条。
//
// 服务器断开空闲的连接后（重启、主备切换、KILL），go-mssqldb 要到读响应时才发现。这时请求已经发出，
// 不知道有没有执行，不能自动重试，只能把错误返回给调用方。
type conn struct {
	*mssql.Conn
	idleSince time.Time
}

// IsValid 由 database/sql 在连接放回池里时调用，记下开始空闲的时间。
func (c *conn) IsValid() bool {
	c.idleSince = time.Now()
	return c.Conn.IsValid()
}

// ResetSession 由 database/sql 在再次使用连接前调用。连续使用的连接不检查，没有额外的往返。
func (c *conn) ResetSession(ctx context.Context) error {
	if err := c.Conn.ResetSession(ctx); err != nil {
		return err
	}
	if time.Since(c.idleSince) > idleCheckAfter && c.Conn.Ping(ctx) != nil {
		return driver.ErrBadConn
	}
	return nil
}
