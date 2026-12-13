// Package rag 装配本地 RAG 的数据、模型、导入和检索入口。
package rag

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/biz"
	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/data/ollama"
	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/data/pgstore"
	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/entry"
	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/ingest"
	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/query"
)

//go:embed translations
var translations embed.FS

type config struct {
	URL      string        `mapstructure:"ollama_url"`
	Embed    string        `mapstructure:"embed_model"`
	Chat     string        `mapstructure:"chat_model"`
	Timeout  time.Duration `mapstructure:"timeout"`
	TopK     int           `mapstructure:"top_k"`
	MinScore float64       `mapstructure:"min_score"`
}

// Module 返回 RAG 模块；Boot 不请求模型，导入、检索和问答按需访问依赖。
func Module() app.Module {
	tr, _ := fs.Sub(translations, "translations")
	var search *query.Service
	var importDoc entry.ImportFunc
	return app.Module{
		Name:         "rag",
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			var cfg config
			if err := a.Config.Decode("rag", &cfg); err != nil {
				return err
			}
			model, err := ollama.New(cfg.URL, cfg.Embed, cfg.Chat, cfg.Timeout)
			if err != nil {
				return err
			}
			if a.DB == nil {
				return errors.New("rag: default postgres connection is required")
			}
			conn, err := a.DB.Default()
			if err != nil {
				return err
			}
			if conn.Dialector.Name() != "postgres" {
				return errors.New("rag: default connection must use postgres")
			}
			db, err := conn.DB()
			if err != nil {
				return err
			}
			store := pgstore.New(db)
			space := fmt.Sprintf("%s:%d", cfg.Embed, biz.Dimensions)
			search, err = query.New(store, model, model, space, cfg.TopK, cfg.MinScore)
			if err != nil {
				return err
			}
			importDoc = func(ctx context.Context, source, ext string, r io.Reader) (int, error) {
				return ingest.Import(ctx, store, model, space, source, ext, r)
			}
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) { entry.Routes(r, search) },
		Commands: func(*app.App) []*cobra.Command {
			return []*cobra.Command{entry.Command(func() entry.ImportFunc { return importDoc })}
		},
	}
}
