//drugox:file crud

package entry

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz/biztest"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/service"
)

// seed 是每个用例开始时库里的记录：ID 1、2、3。
var seed = []biz.Product{{Name: "First"}, {Name: "Second"}, {Name: "Third"}}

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

// runCommand 用 repo 组装 service，执行 Command 的子命令 args，返回标准输出和错误。
// 测试里不加 --tenant-id（bizdb.Flags）：内存里的 repo 不分租户。
func runCommand(t *testing.T, repo biz.ProductRepo, args ...string) (string, error) {
	t.Helper()
	svc := service.NewProductService(biz.NewProductUsecase(repo))
	cmd := Command(t.Context(), func() *service.ProductService { return svc })
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(zhContext(t))
	return out.String(), err
}

// TestCommand 检查命令行的参数、JSON 输出和翻译后的错误提示。
func TestCommand(t *testing.T) {
	repo := biztest.NewRepo(seed...)

	out, err := runCommand(t, repo, "create", "--name", " Pen ", "--description", "blue")
	require.NoError(t, err)
	var created service.Product
	require.NoError(t, json.Unmarshal([]byte(out), &created), out)
	assert.Equal(t, "Pen", created.Name)
	assert.Equal(t, uint64(4), created.ID)

	out, err = runCommand(t, repo, "get", "4")
	require.NoError(t, err)
	assert.Contains(t, out, `"name": "Pen"`)

	out, err = runCommand(t, repo, "list", "--size", "2")
	require.NoError(t, err)
	var page service.ListProductReply
	require.NoError(t, json.Unmarshal([]byte(out), &page), out)
	assert.Equal(t, int64(4), page.Total)
	assert.Len(t, page.Items, 2)

	_, err = runCommand(t, repo, "create")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "name", "the validation message names the field")
	_, err = runCommand(t, repo, "get", "abc")
	require.EqualError(t, err, "ID 不合法")
	_, err = runCommand(t, repo, "get", "9223372036854775808")
	require.EqualError(t, err, "ID 不合法", "IDs over int64 are rejected")
	_, err = runCommand(t, repo, "get", "99")
	require.EqualError(t, err, "记录不存在")
	_, err = runCommand(t, repo, "list", "--size", "101")
	require.Error(t, err)
}
