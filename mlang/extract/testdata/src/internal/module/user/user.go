package user

import (
	"context"

	"github.com/qq1060656096/drugox/mlang"
)

func labels(ctx context.Context, tr *mlang.Translator) []string {
	return []string{
		tr.TC(ctx, "adjective", "Open"),
		tr.TC(ctx, "", "Close"),
		tr.T(ctx, "Save"),
		tr.T(ctx, "Article not found"),
	}
}
