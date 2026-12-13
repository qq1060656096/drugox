// 由 go generate ./cmd/drugox/internal/cli 从 profile.yaml 生成，请勿手动修改。
package cli

import (
	"context"

	"github.com/qq1060656096/drugox/mlang"
)

// profileDescription 翻译模板说明，尚未生成翻译入口的新说明仍显示原文。
func profileDescription(ctx context.Context, description string) string {
	switch description {
	case "HTTP, configuration, logging and multi-language support only; no MySQL or Redis needed":
		return mlang.T(ctx, "HTTP, configuration, logging and multi-language support only; no MySQL or Redis needed")
	case "Single-host article CRUD with SQLite; no cache or external services":
		return mlang.T(ctx, "Single-host article CRUD with SQLite; no cache or external services")
	case "Standard plus a message queue, with an example consumer on Kafka and one on MySQL":
		return mlang.T(ctx, "Standard plus a message queue, with an example consumer on Kafka and one on MySQL")
	case "Lightweight project with a message queue stored in SQLite and an example webhook consumer; no MySQL or Redis needed, cgo required":
		return mlang.T(ctx, "Lightweight project with a message queue stored in SQLite and an example webhook consumer; no MySQL or Redis needed, cgo required")
	case "Local document search and grounded answers with PostgreSQL, pgvector and Ollama":
		return mlang.T(ctx, "Local document search and grounded answers with PostgreSQL, pgvector and Ollama")
	case "Plus with multi-tenancy, a database per tenant, a tenant-scoped cache and the tenant carried through the queue":
		return mlang.T(ctx, "Plus with multi-tenancy, a database per tenant, a tenant-scoped cache and the tenant carried through the queue")
	case "Single-database project with MySQL, Redis, cache and an example CRUD module":
		return mlang.T(ctx, "Single-database project with MySQL, Redis, cache and an example CRUD module")
	}
	return description
}
