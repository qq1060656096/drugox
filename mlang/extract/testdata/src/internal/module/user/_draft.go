package user

import (
	"context"

	"github.com/qq1060656096/drugox/mlang"
)

func draft(ctx context.Context) string {
	return mlang.T(ctx, "Draft file")
}
