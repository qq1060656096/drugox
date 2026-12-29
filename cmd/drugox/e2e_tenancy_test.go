//go:build e2e

package main

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/stretchr/testify/require"
)

// 手工把 module new 生成的模块改成分租户：照生成的 tenant-db 项目 internal/infra/idb 包文档“把模块改成分租户”一节做
// （源文件是 templates/profiles/tenant-db/internal/infra/idb/doc.go），下面每个 stepN、rowsStepN 就是文档的一步，
// 文档改了步骤这里跟着改。文档以模块 product 为例，这里的原文和新文也照 product 写，由 moduleEditor 换成模块自己的名字。

// idbImport、bizImport 是项目里 idb 包和（照 product 写的）模块 biz 包的导入行。
const (
	idbImport = "\t\"" + demoModule + "/internal/infra/idb\"\n"
	bizImport = "\t\"" + demoModule + "/internal/module/product/biz\"\n"
)

// tenantDBsByHand 把 tenant-db 项目里刚生成、迁移还没执行的模块 name 手工改成多库多租户（idb.TenantDBs）：
// 文档“改成 TenantDBs”的 6 步。模块的迁移要是 default 分组的最后一个：每个分组的序号要连续。
func (p *project) tenantDBsByHand(name string) {
	p.t.Helper()
	m := p.editModule(name)
	m.step1Data("TenantDBs", "多库多租户，每个租户一个库，按 ctx 里的租户切库")
	m.step2Repo()
	m.step3Module()
	m.step4Entry()
	m.step5Migration()
	m.step6Test()
	m.formatted()
}

// tenantRowsByHand 把 tenant-db 项目（SQLite）里刚生成、迁移还没执行的模块 name 手工改成单库多租户（idb.TenantRows）：
// 文档“改成 TenantRows”一段，先做“改成 TenantDBs”的第 1、2、3、4、6 步（迁移留在 default 分组），再做另外 4 步。
func (p *project) tenantRowsByHand(name string) {
	p.t.Helper()
	m := p.editModule(name)
	m.step1Data("TenantRows", "单库多租户，表在共享业务库里，用 tenant_id 列区分租户")
	m.step2Repo()
	m.step3Module()
	m.step4Entry()
	m.step6Test()
	m.rowsStep1Migration()
	m.rowsStep2Record()
	m.rowsStep3Queries()
	m.rowsStep4Test()
	m.formatted()
}

// moduleEditor 照文档改一个 module new 生成的模块。文件名相对模块目录，文件名、原文和新文都照样板 product 写。
type moduleEditor struct {
	p     *project
	name  string            // 模块名
	dir   string            // 模块目录 internal/module/<模块名>
	r     *strings.Replacer // 把 product 的各个词形换成本模块的
	job   bool              // 模块是带 --with-job 生成的
	queue bool              // 模块是带 --with-queue 生成的
}

// editModule 返回改模块 name 的 moduleEditor。只支持一个单词、复数加 s 的名字（product、order）：
// 词形的换法比 module new 的简单。
func (p *project) editModule(name string) *moduleEditor {
	t := p.t
	t.Helper()
	require.Regexp(t, `^[a-z]+$`, name, "a module name of one word")
	camel := strings.ToUpper(name[:1]) + name[1:]
	m := &moduleEditor{
		p:    p,
		name: name,
		dir:  "internal/module/" + name,
		r:    strings.NewReplacer("Products", camel+"s", "products", name+"s", "Product", camel, "product", name),
	}
	require.Contains(t, m.read("data/product.go"), `return "`+name+`s"`, "the table of %s is %ss", name, name)
	m.job = strings.Contains(m.read("module.go"), "Jobs: func(")
	m.queue = m.has("entry/consumer.go")
	return m
}

// path 返回模块的文件 file 在项目里的路径。
func (m *moduleEditor) path(file string) string { return m.dir + "/" + m.r.Replace(file) }

// read 返回模块的文件 file 的内容。
func (m *moduleEditor) read(file string) string {
	m.p.t.Helper()
	return m.p.read(m.path(file))
}

// has 报告模块有没有文件 file。
func (m *moduleEditor) has(file string) bool {
	m.p.t.Helper()
	return slices.Contains(m.p.files(path.Dir(m.path(file))), path.Base(m.path(file)))
}

// edit 把模块的文件 file 里唯一的 old 换成 new。
func (m *moduleEditor) edit(file, old, new string) {
	m.p.t.Helper()
	m.p.edit(m.path(file), m.r.Replace(old), m.r.Replace(new))
}

// editN 把模块的文件 file 里的 old 都换成 new，要求正好有 n 处。
func (m *moduleEditor) editN(file string, n int, old, new string) {
	t := m.p.t
	t.Helper()
	name, old, new := m.path(file), m.r.Replace(old), m.r.Replace(new)
	text := m.p.read(name)
	require.Equal(t, n, strings.Count(text, old), "%s contains %q %d times", name, old, n)
	m.p.write(name, strings.ReplaceAll(text, old, new))
}

// editAll 把模块的文件 file 里的 old 都换成 new，至少要有一处。
func (m *moduleEditor) editAll(file, old, new string) {
	t := m.p.t
	t.Helper()
	name, old, new := m.path(file), m.r.Replace(old), m.r.Replace(new)
	text := m.p.read(name)
	require.Contains(t, text, old, name)
	m.p.write(name, strings.ReplaceAll(text, old, new))
}

// importIDB 给模块的文件 file 的 import 加上 idb：放在项目自己的那一组里，排在模块的 biz 包前面。
func (m *moduleEditor) importIDB(file string) {
	m.p.t.Helper()
	m.edit(file, bizImport, idbImport+bizImport)
}

// formatted 按修改步骤整理项目代码。
func (m *moduleEditor) formatted() {
	run(m.p.t, m.p.dir, "gofmt", "-w", m.dir)
}

// step1Data 在 data/data.go 声明模块的租户策略。
func (m *moduleEditor) step1Data(tenancy, how string) {
	m.edit("data/data.go", `import "time"`, `import (
 "time"
`+idbImport+`)

// Tenancy 是本模块的租户策略。
const Tenancy = idb.`+tenancy+" // "+how)
}

// step2Repo 用模块的租户策略取得已绑定的句柄。
func (m *moduleEditor) step2Repo() {
	const file = "data/product.go"
	m.edit(file, `"github.com/qq1060656096/drugox/mdb"`, "")
	m.editAll(file, "mdb.Default.DB(ctx)", "Tenancy.DB(ctx)")

	const svc = "service/product.go"
	m.edit(svc, `"github.com/qq1060656096/drugox/mdb"`, strings.TrimSpace(idbImport))
	m.edit(svc, "type ProductService struct {", "type ProductService struct {\n tenancy idb.Tenancy")
	m.edit(svc, "NewProductService(uc *biz.ProductUsecase", "NewProductService(uc *biz.ProductUsecase, tenancy idb.Tenancy")
	m.edit(svc, "{uc: uc}", "{uc: uc, tenancy: tenancy}")
	m.edit(svc, "mdb.Default.Transaction", "s.tenancy.Transaction")
	m.edit("module.go", "service.NewProductService(uc", "service.NewProductService(uc, data.Tenancy")
}

// step3Module 在入口选库。命令执行时应用才已启动。
func (m *moduleEditor) step3Module() {
	const file = "module.go"
	m.importIDB(file)
	m.edit(file, `if _, err := a.DB.Default(); err != nil {
				return err
			}`, "")
	m.edit(file, "Commands: func(lctx context.Context, _ *app.App)", "Commands: func(lctx context.Context, a *app.App)")
	m.edit(file, `return []*cobra.Command{entry.Command(lctx, func() *service.ProductService { return svc })}`, `cmd:=entry.Command(lctx,data.Tenancy.Command(a),func() *service.ProductService { return svc })
 idb.Flags(lctx,cmd,data.Tenancy)
 return []*cobra.Command{cmd}`)
	if m.has("entry/http.go") {
		m.edit(file, "func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) }", "func(r chi.Router, a *app.App) { entry.NewHTTP(svc).Routes(r.With(data.Tenancy.Middleware(a.DB))) }")
	}
	if m.queue {
		m.edit(file, "Handler: c.ProductCreated", "Handler: data.Tenancy.Consumer(a.DB,c.ProductCreated)")
	}
	if m.job {
		m.edit(file, "out, err := svc.PurgeInactiveProducts(ctx)", `return data.Tenancy.Each(ctx,a.DB,func(ctx context.Context)error{
 out, err := svc.PurgeInactiveProducts(ctx)`)
		m.edit(file, `"count", out.Deleted)
					return nil`, `"count", out.Deleted)
 return nil
 })`)
	}
}

// step4Entry 是第 4 步，entry：各入口把 ErrUnknownTenant 转成自己的错误，命令从 --tenant-id 取租户放进 ctx。
func (m *moduleEditor) step4Entry() {
	m.p.t.Helper()
	// entry/cmd.go：create、get、list 三处的 ctx，cmdError 加一个分支
	m.importIDB("entry/cmd.go")
	m.importIDB("entry/cmd_test.go")
	m.edit("entry/cmd_test.go", "Command(t.Context(), func()", "Command(t.Context(), idb.CommandContext, func()")
	m.editAll("entry/cmd.go", "(lctx context.Context, svc", "(lctx context.Context, commandContext func(*cobra.Command)(context.Context,error),svc")
	m.editAll("entry/cmd.go", "Command(lctx, svc)", "Command(lctx,commandContext,svc)")
	m.editN("entry/cmd.go", 3, `			ctx := cmd.Context()
`, `			ctx, err := commandContext(cmd)
			if err != nil {
				return err
			}
`)
	m.edit("entry/cmd.go", `	case errors.Is(err, biz.ErrNotFound):
		return errors.New(mlang.T(ctx, "Record not found"))
`, `	case errors.Is(err, biz.ErrNotFound):
		return errors.New(mlang.T(ctx, "Record not found"))
	case errors.Is(err, idb.ErrUnknownTenant):
		return errors.New(idb.TenantMessage(ctx, err))
`)

	// entry/http.go：httpError 最后的 return err 前面加一段；发布的程序没有 serve 时没有这个文件
	if m.has("entry/http.go") {
		m.importIDB("entry/http.go")
		m.edit("entry/http.go", `		return mhttpx.NotFound(mlang.T(ctx, "Record not found"))
	}
	return err
`, `		return mhttpx.NotFound(mlang.T(ctx, "Record not found"))
	}
	if errors.Is(err, idb.ErrUnknownTenant) {
		return mhttpx.BadRequest(idb.TenantMessage(ctx, err))
	}
	return err
`)
	}

	// entry/consumer.go（--with-queue）：认不出租户的消息直接进死信
	if m.queue {
		m.importIDB("entry/consumer.go")
		m.edit("entry/consumer.go", `if errors.Is(err, biz.ErrNotFound) {`, `if errors.Is(err, biz.ErrNotFound) || errors.Is(err, idb.ErrUnknownTenant) {`)
	}
}

// step5Migration 是第 5 步：模块的迁移文件从 migrations/default/ 移到 migrations/tenant/，序号接在 tenant 分组
// 已有迁移的后面，文件名的其余部分不变；default 分组空了就删掉目录（空的分组目录编译不过）。
func (m *moduleEditor) step5Migration() {
	p, t := m.p, m.p.t
	t.Helper()
	from := m.migration()
	all := p.files("migrations/default")
	require.Equal(t, all[len(all)-1], path.Base(from), "the migration of %s is the last one in migrations/default", m.name)
	_, rest, _ := strings.Cut(path.Base(from), "_")
	to := fmt.Sprintf("migrations/tenant/%06d_%s", len(p.files("migrations/tenant"))+1, rest)
	p.write(to, p.read(from))
	require.NoError(t, removeAll(p, from))
	if len(p.files("migrations/default")) == 0 {
		require.NoError(t, removeAll(p, "migrations/default"))
	}
}

// migration 返回模块在 migrations/default/ 里的那个迁移文件。
func (m *moduleEditor) migration() string {
	m.p.t.Helper()
	var found []string
	for _, file := range m.p.files("migrations/default") {
		if strings.Contains(file, "."+m.name+".") {
			found = append(found, "migrations/default/"+file)
		}
	}
	require.Len(m.p.t, found, 1, "the migration of %s", m.name)
	return found[0]
}

// step6Test 从 idb/idbtest 取得同时包含租户和数据库的上下文。
func (m *moduleEditor) step6Test() {
	// 内存仓储没有租户，单元测试仍绑定默认库。真实回滚测试要选和仓储一致的库。
	for _, name := range []string{"service/product_test.go", "service/event_test.go", "entry/http_test.go", "entry/cmd_test.go", "entry/consumer_test.go"} {
		if !m.has(name) {
			continue
		}
		if name != "entry/cmd_test.go" {
			m.importIDB(name)
		}
		call := regexp.MustCompile(m.r.Replace(`NewProductService\(biz\.NewProductUsecase\((repo|biztest\.NewRepo\(\))\)`))
		text := m.read(name)
		require.Regexp(m.p.t, call, text)
		m.p.write(m.path(name), call.ReplaceAllString(text, "$0, idb.NoTenant"))
	}
	const svc = "service/product_test.go"
	m.edit(svc, `"github.com/qq1060656096/drugox/mdb"`, `tenanttest "`+demoModule+`/internal/infra/idb/idbtest"`)
	m.edit(svc, "_, db := idbtest.Open(t)", "dbs := tenanttest.Open(t, data.Tenancy)")
	m.edit(svc, "mdb.Default.WithDB(t.Context(), db)", "tenanttest.Context(t, dbs, data.Tenancy)")
	m.edit(svc, "failedProductRepo{repo}))", "failedProductRepo{repo}), data.Tenancy)")

	const file = "data/product_test.go"
	m.edit(file, `"`+demoModule+`/internal/infra/idbtest"`, `"`+demoModule+`/internal/infra/idb/idbtest"`)
	m.edit(file, `"github.com/qq1060656096/drugox/mdb"`, "")
	m.editAll(file, "_, db := idbtest.Open(t)", "dbs:=idbtest.Open(t,Tenancy)")
	m.editAll(file, "mdb.Default.WithDB(t.Context(), db)", "idbtest.Context(t,dbs,Tenancy)")
	if m.job {
		m.edit(file, "require.NoError(t, db.WithContext(ctx).Model(&record{})", `db,err:=Tenancy.DB(ctx)
 require.NoError(t,err)
 require.NoError(t, db.Model(&record{})`)
	}
}

// rowsStep1Migration 是“改成 TenantRows”的第 1 步：建表的迁移（SQLite）加 tenant_id 列和索引 (tenant_id, id)。
func (m *moduleEditor) rowsStep1Migration() {
	p, t := m.p, m.p.t
	t.Helper()
	file := m.migration()
	require.True(t, strings.HasSuffix(file, ".sqlite.sql"), "%s is the SQLite migration", file)
	p.edit(file, "    name        TEXT     NOT NULL,",
		"    tenant_id   TEXT     NOT NULL,                   -- 租户 ID\n    name        TEXT     NOT NULL,")
	p.edit(file, m.r.Replace("CREATE INDEX idx_products_status ON products (status);\n"),
		m.r.Replace("CREATE INDEX idx_products_status ON products (status);\nCREATE INDEX idx_products_tenant ON products (tenant_id, id);\n"))
}

// rowsStep2Record 是“改成 TenantRows”的第 2 步，data/product.go：import 加 idb，record 加字段 TenantID，加上函数 rows。
func (m *moduleEditor) rowsStep2Record() {
	m.p.t.Helper()
	const file = "data/product.go"
	m.importIDB(file)
	m.edit(file, "\tID          uint64\n", "\tID          uint64\n\tTenantID    string\n")
	m.edit(file, "// find 在 db 上读", `// rows 返回在 tx 上读写表 products 里 ctx 的租户的行的查询，本模块的读写都从它开始。
func rows(tx *gorm.DB) *gorm.DB {
	q := tx.Model(&record{})
	id, err := idb.TenantID(tx.Statement.Context)
	if err != nil {
		_ = q.AddError(err)
		return q
	}
	return q.Where("tenant_id = ?", id)
}

// find 在 db 上读`)
}

// rowsStep3Queries 是“改成 TenantRows”的第 3 步，data/product.go：读写改成从 rows 开始，Save 新建时填上租户；
// PurgeInactive（--with-job）处理所有租户的行，不用改。左边是做完 step2Repo 之后的写法。
func (m *moduleEditor) rowsStep3Queries() {
	m.p.t.Helper()
	const file = "data/product.go"
	m.edit(file, `db.Model(&record{}).Where("id = ?", p.ID)`, `rows(db).Where("id = ?", p.ID)`)                // Update
	m.edit(file, `db.Model(&record{}).Count(&total)`, `rows(db).Count(&total)`)                                // List
	m.edit(file, `db.Order("id DESC")`, `rows(db).Order("id DESC")`)                                           // List
	m.edit(file, `db.Where("id = ?", id).Delete(&record{})`, `rows(db).Where("id = ?", id).Delete(&record{})`) // Delete
	m.edit(file, `db.Where("id = ?", id).First(&rec)`, `rows(db).Where("id = ?", id).First(&rec)`)             // find
	m.edit(file, "rec := toRecord(p)", `id,err:=idb.TenantID(ctx)
 if err!=nil{return nil,err}
 rec:=toRecord(p)
 rec.TenantID=id`)
}

// rowsStep4Test 是“改成 TenantRows”的第 4 步：在 data/product_test.go 里加一个测试，用 idbtest.WithTenant 换租户，
// 检查一个租户读不到、改不了、删不了另一个租户的行。测试的代码文档里没有，是这里照文档的要求写的：
// 新记录用样板测试里的 newProduct（工厂 biz.NewProduct）造，和样板自己的测试一样。
func (m *moduleEditor) rowsStep4Test() {
	m.p.t.Helper()
	const file = "data/product_test.go"
	m.edit(file, "import (", `import (
 "github.com/qq1060656096/drugox/mtenant"`)
	m.p.write(m.path(file), m.read(file)+m.r.Replace(`
// TestTenantsKeepTheirRows 检查一个租户读不到、改不了、删不了另一个租户的行，ctx 里没有租户时不能新建。
func TestTenantsKeepTheirRows(t *testing.T) {
	dbs := idbtest.Open(t, Tenancy)
	repo := NewProductRepo()
	a:=idbtest.Context(t,dbs,Tenancy)
 b:=mtenant.WithID(a,"b")

	mine, err := repo.Save(a, newProduct(t, biz.CreateProductParams{Name: "Desk"}))
	require.NoError(t, err)
	_, err = repo.FindByID(b, mine.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = repo.Update(b, &biz.Product{ID: mine.ID, Name: "Taken", Status: biz.StatusActive})
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.ErrorIs(t, repo.Delete(b, mine.ID), biz.ErrNotFound)
	_, total, err := repo.List(b, 1, 10)
	require.NoError(t, err)
	assert.Zero(t, total)

	got, err := repo.FindByID(a, mine.ID)
	require.NoError(t, err)
	assert.Equal(t, "Desk", got.Name, "the row of tenant a is untouched")
	_, err = repo.Save(mtenant.WithID(a,""), newProduct(t, biz.CreateProductParams{Name: "Nobody"}))
	require.Error(t, err, "no tenant in ctx")
}
`))
}
