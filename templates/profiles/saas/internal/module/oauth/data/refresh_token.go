package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
)

// record 是表 tenant_refresh_token 的一行，每一列的意思见 migrations/default/ 里模块是 oauth 的迁移。
// 不直接用 biz.RefreshToken：表结构和业务对象可以各自变化。
type record struct {
	ID        uint64 `gorm:"column:refresh_token_id;primaryKey"` // 自增，插入后 gorm 填上
	TokenHash string
	TenantID  uint64
	AccountID uint64
	ChainID   string
	ExpiresAt time.Time
	UsedAt    *time.Time // nil 写成 NULL，下面的指针也是
	RevokedAt *time.Time
	// 表里还有一列 reuse_count，只有 Rotate 的 UPDATE 写它，插入时用默认值 0，所以不在这里
	// 时间由 biz 给，关掉 gorm 的自动填：不然忘了给时，gorm 会悄悄填上它自己取的当前时间
	CreatedAt time.Time `gorm:"autoCreateTime:false"`
}

// TableName 返回表名 tenant_refresh_token，告诉 gorm 不要按结构体名推断。
func (record) TableName() string { return "tenant_refresh_token" }

// toBiz 把 record 转成 biz.RefreshToken。有的驱动按本地时区返回时间，这里都换成 UTC。
func (rec record) toBiz() *biz.RefreshToken {
	return &biz.RefreshToken{
		ID:        rec.ID,
		TokenHash: rec.TokenHash,
		TenantID:  rec.TenantID,
		AccountID: rec.AccountID,
		ChainID:   rec.ChainID,
		ExpiresAt: rec.ExpiresAt.UTC(),
		UsedAt:    utc(rec.UsedAt),
		RevokedAt: utc(rec.RevokedAt),
		CreatedAt: rec.CreatedAt.UTC(),
	}
}

// utc 把可以为空的时间 t 换成 UTC。
func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// toRecord 把 biz.RefreshToken 转成 record。
func toRecord(t *biz.RefreshToken) record {
	return record{
		ID:        t.ID,
		TokenHash: t.TokenHash,
		TenantID:  t.TenantID,
		AccountID: t.AccountID,
		ChainID:   t.ChainID,
		ExpiresAt: t.ExpiresAt,
		UsedAt:    t.UsedAt,
		RevokedAt: t.RevokedAt,
		CreatedAt: t.CreatedAt,
	}
}

// refreshTokenRepo 是 biz.RefreshTokenRepo 的实现：用 gorm 读写表 tenant_refresh_token，不用缓存。
// 本包加的错误文字里不带 refresh token 的哈希。
type refreshTokenRepo struct{}

// NewRefreshTokenRepo 返回在公共库上存取的 biz.RefreshTokenRepo。
func NewRefreshTokenRepo() biz.RefreshTokenRepo {
	return &refreshTokenRepo{}
}

// Save 插入 refresh token t，返回填上 ID 的整条记录，不修改 t。
func (r *refreshTokenRepo) Save(ctx context.Context, t *biz.RefreshToken) (*biz.RefreshToken, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	// 密码登录只插入一条记录，省去 GORM 为这次写入额外开启的事务。
	// 已有的外层事务仍由调用方控制。续期的多步写入由 Rotate 单独处理。
	return create(db.Session(&gorm.Session{SkipDefaultTransaction: true}), t)
}

// FindByHash 按哈希找一张 refresh token；找不到返回 biz.ErrNotFound。哈希有唯一键，最多一行。
func (r *refreshTokenRepo) FindByHash(ctx context.Context, hash string) (*biz.RefreshToken, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	var rec record
	err = db.Where("token_hash = ?", hash).Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, biz.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("oauth: find refresh token: %w", err)
	}
	return rec.toBiz(), nil
}

// Rotate 在一个事务里用掉 oldID 这张，再插入 next，返回 next 填上 ID 的整条记录。
//
// 先当它没用过来标；没改到行，再当它用过还不到 grace，把 reuse_count 加一；还没改到就返回 biz.ErrStale，事务回滚，next 没有存。
// 两个请求同时拿同一张续期时，后到的 UPDATE 等前一个事务结束，那时已经用过了，走的是第二条。
//
// 用过的那次也要改这一行，不能查一下就插入：改了才占得住它，同时在作废这条链的 RevokeChain 要等这个事务结束，
// 不会漏掉刚插入的那一张。
func (r *refreshTokenRepo) Rotate(ctx context.Context, oldID uint64, now time.Time, grace time.Duration, next *biz.RefreshToken) (*biz.RefreshToken, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	res := db.Exec(
		"UPDATE tenant_refresh_token SET used_at = ? WHERE refresh_token_id = ? AND used_at IS NULL AND revoked_at IS NULL",
		now, oldID)
	if res.Error != nil {
		return nil, fmt.Errorf("oauth: mark refresh token %d used: %w", oldID, res.Error)
	}
	if res.RowsAffected == 0 {
		res = db.Exec(
			"UPDATE tenant_refresh_token SET reuse_count = reuse_count + 1 WHERE refresh_token_id = ? AND used_at > ? AND revoked_at IS NULL",
			oldID, now.Add(-grace))
		if res.Error != nil {
			return nil, fmt.Errorf("oauth: reuse refresh token %d: %w", oldID, res.Error)
		}
	}
	if res.RowsAffected == 0 {
		return nil, biz.ErrStale
	}
	return create(db, next)
}

// RevokeChain 把链 chainID 上还没作废的都标成在 now 作废，用过的、没用过的一起；
// 已经作废的不动，原来的作废时间留着。链上一张都没有也不算错。
//
// 改到没有行可改为止：正好有别的请求在这条链上续期时，第一条 UPDATE 会等它的事务结束，
// 但是在 PostgreSQL 这样的数据库上看不到它刚插入的那一张，要再执行一次才改得到。
func (r *refreshTokenRepo) RevokeChain(ctx context.Context, chainID string, now time.Time) error {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return err
	}
	for {
		res := db.Exec(
			"UPDATE tenant_refresh_token SET revoked_at = ? WHERE chain_id = ? AND revoked_at IS NULL", now, chainID)
		if res.Error != nil {
			return fmt.Errorf("oauth: revoke chain %s: %w", chainID, res.Error)
		}
		if res.RowsAffected == 0 {
			return nil
		}
	}
}

// create 在 db 上插入 t，返回填上 ID 的整条记录，不修改 t。db 带着 ctx，可以是事务。
func create(db *gorm.DB, t *biz.RefreshToken) (*biz.RefreshToken, error) {
	rec := toRecord(t)
	if err := db.Create(&rec).Error; err != nil {
		return nil, fmt.Errorf("oauth: create refresh token: %w", err)
	}
	return rec.toBiz(), nil
}

// NewSessionRepo 返回管理账号登录会话的仓储。
func NewSessionRepo() biz.SessionRepo { return &refreshTokenRepo{} }

// RevokeAccount 在调用方的公共库事务里把租户 tenantID 的账号 accountID 还没作废的 refresh token 都标成在 now 作废
// （存成 UTC、截到微秒），用过的、没用过的一起；已经作废的不动，原来的作废时间留着。一张都没有不算错。
// 不看 ctx 里的租户。
//
// 改到没有行可改为止：正好有请求在续期时，第一条 UPDATE 会等它的事务结束，但是在 PostgreSQL 这样的数据库上
// 看不到它刚插入的那一张，要再执行一次才改得到。
//
// 它管不到之后才插入的：正好在这时用密码登录、已经查过账号状态的请求，可能在这之后才存下它的 refresh token。
// 已经发出的 access token 也不受影响，不过停用、删除的账号下一次请求就进不来（鉴权每次都查账号）。
func (r *refreshTokenRepo) RevokeAccount(ctx context.Context, tenantID, accountID uint64, now time.Time) error {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return err
	}
	now = now.UTC().Truncate(time.Microsecond)
	for {
		res := db.Exec(
			"UPDATE tenant_refresh_token SET revoked_at = ? WHERE tenant_id = ? AND account_id = ? AND revoked_at IS NULL",
			now, tenantID, accountID)
		if res.Error != nil {
			return fmt.Errorf("oauth: revoke refresh tokens of account %d of tenant %d: %w", accountID, tenantID, res.Error)
		}
		if res.RowsAffected == 0 {
			return nil
		}
	}
}
