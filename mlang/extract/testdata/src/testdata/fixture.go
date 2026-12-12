package testdata

import (
	"context"

	"github.com/qq1060656096/drugox/mlang"
)

func fixture(ctx context.Context) string {
	return mlang.T(ctx, "Fixture")
}
