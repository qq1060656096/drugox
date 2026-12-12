package article

import (
	"context"

	"github.com/qq1060656096/drugox/mlang"
)

// Handler 处理文章请求。
type Handler struct {
	tr *mlang.Translator
}

func (h *Handler) messages(ctx context.Context, n int) []string {
	return []string{
		h.tr.T(ctx, "Article not found"),
		mlang.TC(ctx, "verb", "Open"),
		mlang.FormatPlural(ctx, n, "{{.Count}} item", "{{.Count}} items"),
		mlang.T(ctx, "Version 2.0 is out. "+
			`Update now.`),
		mlang.T(ctx, "Save"),
	}
}
