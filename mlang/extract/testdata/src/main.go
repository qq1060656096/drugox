package main

import (
	"context"
	"net/http"

	"github.com/qq1060656096/drugox/mlang"
)

func messages(ctx context.Context, code int) []string {
	return []string{
		mlang.T(ctx, "Save"),
		mlang.T(ctx, http.StatusText(code)),
	}
}
