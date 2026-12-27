package txn

import (
	"context"
	"fmt"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
)

// Consume 在调用方的公共库事务里把验证码 codeID 标成在 now 用掉。已经用掉了，或者没有这一条，返回 biz.ErrInvalidCode。
// 用一条带条件的 UPDATE 完成：两个事务同时用同一条验证码，后到的等前一个提交后改不到行，只有一个成功。
func Consume(ctx context.Context, codeID uint64, now time.Time) error {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return err
	}
	res := db.Exec("UPDATE verification_code SET used_at = ? WHERE verification_code_id = ? AND used_at IS NULL", now.UTC(), codeID)
	if res.Error != nil {
		return fmt.Errorf("verification: consume code %d: %w", codeID, res.Error)
	}
	if res.RowsAffected == 0 {
		return biz.ErrInvalidCode
	}
	return nil
}
