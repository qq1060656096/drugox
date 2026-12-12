package entry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/profiles/saas/internal/infra/tenantdb"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/biz/biztest"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/service"
)

// zhContext 返回带翻译器的 ctx，和 app 执行模块命令时一样：默认语言 zh-CN，
// 加载了 mvalid 和本模块的翻译（测试的当前目录是 entry/）。
func zhContext(t *testing.T) context.Context {
	t.Helper()
	tr, err := mlang.New(mlang.Config{SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(mvalid.TranslationsFS()))
	require.NoError(t, tr.Load(os.DirFS("../translations")))
	return mlang.WithTranslator(t.Context(), tr)
}

// testTenant 是命令测试默认用的租户 ID。
const testTenant = "acme"

// runCommand 用 repo 组装 service，在 ctx 下执行 Command 的子命令 args，加上 --tenant testTenant，返回标准输出和错误。
func runCommand(ctx context.Context, repo biz.ArticleRepo, args ...string) (string, error) {
	return execute(ctx, repo, append(args, "--tenant", testTenant)...)
}

// execute 用 repo 组装 service，在 ctx 下执行 Command 的子命令 args，返回标准输出和错误。
func execute(ctx context.Context, repo biz.ArticleRepo, args ...string) (string, error) {
	svc := service.NewArticleService(biz.NewArticleUsecase(repo))
	cmd := Command(func() *service.ArticleService { return svc })
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(ctx)
	return out.String(), err
}

func TestCommand(t *testing.T) {
	zh := zhContext(t)
	tests := []struct {
		name    string
		ctx     context.Context
		args    []string
		wantErr string // 为空时要求成功
		check   func(t *testing.T, out string, repo *biztest.Repo)
	}{
		{
			name: "get", ctx: zh, args: []string{"get", "2"},
			check: func(t *testing.T, out string, _ *biztest.Repo) {
				var got service.Output
				require.NoError(t, json.Unmarshal([]byte(out), &got), out)
				assert.Equal(t, uint64(2), got.ID)
				assert.Equal(t, "Second", got.Title)
				assert.Equal(t, biz.StatusDraft, got.Status)
			},
		},
		{name: "get not found", ctx: zh, args: []string{"get", "99"}, wantErr: "记录不存在"},
		{name: "get not found in source language", ctx: t.Context(), args: []string{"get", "99"}, wantErr: "Record not found"},
		{name: "get invalid id", ctx: zh, args: []string{"get", "abc"}, wantErr: "ID 不合法"},
		{name: "get zero id", ctx: zh, args: []string{"get", "0"}, wantErr: "ID 不合法"},
		{
			name: "create with default status", ctx: zh, args: []string{"create", "--title", "Hello", "--body", "World"},
			check: func(t *testing.T, out string, repo *biztest.Repo) {
				var got service.Output
				require.NoError(t, json.Unmarshal([]byte(out), &got), out)
				assert.Equal(t, uint64(4), got.ID)
				assert.Equal(t, biz.StatusDraft, got.Status)
				saved, err := repo.Get(t.Context(), 4)
				require.NoError(t, err)
				assert.Equal(t, "World", saved.Body)
			},
		},
		{
			name: "create published", ctx: zh, args: []string{"create", "--title", "Hello", "--status", "published"},
			check: func(t *testing.T, out string, _ *biztest.Repo) {
				var got service.Output
				require.NoError(t, json.Unmarshal([]byte(out), &got), out)
				assert.Equal(t, biz.StatusPublished, got.Status)
			},
		},
		{name: "create without title", ctx: zh, args: []string{"create", "--body", "World"}, wantErr: "title 不能为空"},
		{
			name: "create with invalid fields", ctx: zh, args: []string{"create", "--status", "deleted"},
			wantErr: "title 不能为空; status 必须是以下值之一：draft, published",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := biztest.NewRepo(seed...)
			out, err := runCommand(tt.ctx, repo, tt.args...)
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.Empty(t, out)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testTenant, repo.Tenant(), "--tenant is put into ctx")
			tt.check(t, out, repo)
		})
	}
}

// TestCommandTenant 检查 --tenant：没有指定、不合规时不调用 service；租户没有租户库时提示租户不存在。
func TestCommandTenant(t *testing.T) {
	zh := zhContext(t)
	for _, args := range [][]string{
		{"get", "1"},
		{"create", "--title", "Hello"},
		{"get", "1", "--tenant", "a:b"},
		{"--tenant", "", "create", "--title", "Hello"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			repo := biztest.NewRepo(seed...)
			repo.FailOn = args[0] // 调用到 repo 时会返回错误，断言里能看出来
			_, err := execute(zh, repo, args...)
			assert.EqualError(t, err, "租户无效或缺失")
		})
	}

	t.Run("unknown tenant", func(t *testing.T) {
		repo := biztest.NewRepo(seed...)
		repo.FailOn, repo.Err = "get", fmt.Errorf("data: %w", tenantdb.ErrUnknownTenant)
		_, err := execute(zh, repo, "--tenant", "nobody", "get", "1")
		assert.EqualError(t, err, "租户不存在")
		assert.Equal(t, "nobody", repo.Tenant(), "the flag works before the subcommand too")
	})
}

// TestCommandStorageError 检查 service 返回的其他错误原样返回，交给 app.Main 打印。
func TestCommandStorageError(t *testing.T) {
	for _, tt := range []struct {
		name string // 也是出错的操作名，见 biztest.Repo 的 FailOn
		args []string
	}{
		{name: "get", args: []string{"get", "1"}},
		{name: "create", args: []string{"create", "--title", "Hello"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := biztest.NewRepo(seed...)
			repo.FailOn = tt.name
			_, err := runCommand(t.Context(), repo, tt.args...)
			assert.ErrorIs(t, err, biztest.ErrStorage)
		})
	}
}
