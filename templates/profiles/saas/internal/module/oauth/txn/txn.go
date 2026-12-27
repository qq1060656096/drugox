package txn

import (
	"context"
	"fmt"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
)

// RevokeAccount 在调用方的公共库事务里把租户 tenantID 的账号 accountID 还没作废的 refresh token 都标成在 now 作废
// （存成 UTC、截到微秒），用过的、没用过的一起；已经作废的不动，原来的作废时间留着。一张都没有不算错。
// 不看 ctx 里的租户。
//
// 改到没有行可改为止：正好有请求在续期时，第一条 UPDATE 会等它的事务结束，但是在 PostgreSQL 这样的数据库上
// 看不到它刚插入的那一张，要再执行一次才改得到。
//
// 它管不到之后才插入的：正好在这时用密码登录、已经查过账号状态的请求，可能在这之后才存下它的 refresh token。
// 已经发出的 access token 也不受影响，不过停用、删除的账号下一次请求就进不来（鉴权每次都查账号）。
func RevokeAccount(ctx context.Context, tenantID, accountID uint64, now time.Time) error {
	db, err := iscope.DB(ctx, iscope.Public)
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
