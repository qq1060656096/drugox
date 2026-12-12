package skip

import (
	"context"

	"github.com/qq1060656096/drugox/mlang"
)

func skip(ctx context.Context) string {
	return mlang.T(ctx, "Underscore directory")
}
