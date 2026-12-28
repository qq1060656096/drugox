package isequence

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
)

// 号段的名字，领号时传给 Next。
const (
	// TenantCode 是租户编号的号段：全平台共用，租户 ID 传 0；领到的编号如 GS000001。
	TenantCode = "tenant_code"
	// AccountCode 是账号编号的号段：每家租户各数各的，租户 ID 传那家租户的；领到的编号如 00000001。
	AccountCode = "account_code"
)

// ErrNotDefined 表示没有这个号段：这家租户下还没有建过这个名字的，要先用 Define 建。
var ErrNotDefined = errors.New("isequence: not defined")

// Rule 是一个号段：属于谁、叫什么、编号怎么拼。
type Rule struct {
	// TenantID 是号段所属的租户，全平台共用的号段是 0。
	TenantID uint64
	// Name 是号段的名字，如 AccountCode，最长 64 个字符，同一家租户里不能重复。
	Name string
	// Prefix 是编号的前缀，如 GS，最长 16 个字符，可以为空。
	Prefix string
	// Separator 是放在前缀和序号之间的字符，最多 1 个，可以为空。
	Separator string
	// PadWidth 是序号前面补 0 补到几位，超过就照实写；0 表示不补。
	PadWidth int
}

// record 是表 sequence 的一行里拼编号要用的列。
// Oracle 把空字符串存成 NULL，gorm 把 NULL 读成空字符串，所以 Prefix、Separator 不用另外处理。
type record struct {
	Prefix       string
	Separator    string `gorm:"column:separator_char"`
	CurrentValue uint64
	PadWidth     int
}

// TableName 返回表名 sequence。
func (record) TableName() string { return "sequence" }

// code 拼出编号：前缀 + 分隔符 + 前面补 0 的序号。
func (rec record) code() string {
	return fmt.Sprintf("%s%s%0*d", rec.Prefix, rec.Separator, rec.PadWidth, rec.CurrentValue)
}

// Database 提供调用方绑定的事务句柄。
type Database interface {
	DB(context.Context) (*gorm.DB, error)
}

// database 要求调用方明确指定领号的库，号段必须和业务写入位于同一事务。
func database(ctx context.Context, d Database, tenantID uint64) (*gorm.DB, error) {
	db, err := d.DB(ctx)
	if err != nil {
		return nil, err
	}
	if _, ok := db.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return nil, ErrTransactionRequired
	}
	if d == idb.Business {
		id, err := idb.TenantID(ctx)
		if err != nil {
			return nil, err
		}
		if id != tenantID {
			return nil, idb.ErrTenantChanged
		}
	}
	return db, nil
}

// ErrTransactionRequired 表示传入的数据库句柄没有开启事务。
var ErrTransactionRequired = errors.New("isequence: transaction required")

// Define 在调用方的事务里建号段 r，从 0 开始，领到的第一个序号是 1。
// 这家租户已经有这个名字的号段时返回数据库报的主键冲突，这时要让整个事务回滚：PostgreSQL 上出过错的事务不能再用。
func Define(ctx context.Context, d Database, r Rule, now time.Time) error {
	db, err := database(ctx, d, r.TenantID)
	if err != nil {
		return err
	}
	now = now.UTC()
	err = db.Exec("INSERT INTO sequence (tenant_id, name, prefix, separator_char, current_value, pad_width, created_at, updated_at) VALUES (?, ?, ?, ?, 0, ?, ?, ?)",
		r.TenantID, r.Name, r.Prefix, r.Separator, r.PadWidth, now, now).Error
	if err != nil {
		return fmt.Errorf("isequence: define %q of tenant %d: %w", r.Name, r.TenantID, err)
	}
	return nil
}

// Defined 返回租户 tenantID 有没有号段 name，不加锁。领号前不知道建没建过时先用它判断，没有就 Define：
// 不要先调 Next、看到 ErrNotDefined 再建，见 Next。
func Defined(ctx context.Context, d Database, tenantID uint64, name string) (bool, error) {
	db, err := database(ctx, d, tenantID)
	if err != nil {
		return false, err
	}
	var n int64
	if err := db.Model(&record{}).Where("tenant_id = ? AND name = ?", tenantID, name).Count(&n).Error; err != nil {
		return false, fmt.Errorf("isequence: find %q of tenant %d: %w", name, tenantID, err)
	}
	return n > 0, nil
}

// Next 在调用方的事务里领租户 tenantID 的号段 name 的下一个编号，全平台共用的号段 tenantID 传 0。
// 没有这个号段时返回包着 ErrNotDefined 的错误，事务还能接着用。但是不要靠它来决定建不建，要用 Defined：
// 改一行不存在的，MySQL 会锁住那一行该在的空隙直到事务结束，几个事务都锁着它、再各自插入就是死锁。
//
// 必须在事务里调：事务提交，号才算发出去；事务回滚，号退回去，下一个来领的拿到的还是它。
// 从领号到事务结束，别人都领不了同一个号段，所以事务里不要做慢的事。
func Next(ctx context.Context, d Database, tenantID uint64, name string, now time.Time) (string, error) {
	db, err := database(ctx, d, tenantID)
	if err != nil {
		return "", err
	}
	// 这条 UPDATE 占住这一行直到事务结束，同时来领的在这里排队，所以下面读的时候不用再加锁
	res := db.Exec("UPDATE sequence SET current_value = current_value + 1, updated_at = ? WHERE tenant_id = ? AND name = ?",
		now.UTC(), tenantID, name)
	if res.Error != nil {
		return "", fmt.Errorf("isequence: next %q of tenant %d: %w", name, tenantID, res.Error)
	}
	if res.RowsAffected == 0 {
		return "", fmt.Errorf("%w: %q of tenant %d", ErrNotDefined, name, tenantID)
	}
	// 在同一个事务里读，看到的就是自己刚改的值
	var rec record
	if err := db.Where("tenant_id = ? AND name = ?", tenantID, name).Take(&rec).Error; err != nil {
		return "", fmt.Errorf("isequence: next %q of tenant %d: read back: %w", name, tenantID, err)
	}
	return rec.code(), nil
}
