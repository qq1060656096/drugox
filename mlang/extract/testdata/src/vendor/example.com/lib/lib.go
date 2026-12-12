package lib

import (
	"context"

	"github.com/qq1060656096/drugox/mlang"
)

func vendored(ctx context.Context) string {
	return mlang.T(ctx, "Vendored")
}
