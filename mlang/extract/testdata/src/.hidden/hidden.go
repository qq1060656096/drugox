package hidden

import (
	"context"

	"github.com/qq1060656096/drugox/mlang"
)

func hidden(ctx context.Context) string {
	return mlang.T(ctx, "Hidden directory")
}
