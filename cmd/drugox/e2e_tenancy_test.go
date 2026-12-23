//go:build e2e

package main

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 手工把 module new 生成的模块改成分租户：照生成的 saas 项目 internal/infra/idb 包文档“把模块改成分租户”一节做
// （源文件是 templates/profiles/saas/internal/infra/idb/doc.go），下面每个 stepN、rowsStepN 就是文档的一步，
// 文档改了步骤这里跟着改。文档以模块 product 为例，这里的原文和新文也照 product 写，由 moduleEditor 换成模块自己的名字。

// idbImport、bizImport 是项目里 idb 包和（照 product 写的）模块 biz 包的导入行。
const (
	idbImport = "\t\"" + demoModule + "/internal/infra/idb\"\n"
	bizImport = "\t\"" + demoModule + "/internal/module/product/biz\"\n"
)

// tenantDBsByHand 把 saas 项目里刚生成、迁移还没执行的模块 name 手工改成多库多租户（idb.TenantDBs）：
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

// tenantRowsByHand 把 saas 项目（SQLite）里刚生成、迁移还没执行的模块 name 手工改成单库多租户（idb.TenantRows）：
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

// through 把模块的文件 file 里函数 fn 的一段换成 new：从含 from 的那一行到含 to 的那一行，都是整行，两端都换掉。
// fn 是函数的开头（文件里只出现一次，函数到下一个顶格的 } 为止），from 在函数里只出现一次，to 取 from 后面的第一处。
func (m *moduleEditor) through(file, fn, from, to, new string) {
	m.p.t.Helper()
	m.lines(file, fn, from, to, true, new)
}

// upTo 和 through 一样，但换到含 to 的那一行的前一行为止，含 to 的那一行不动。
func (m *moduleEditor) upTo(file, fn, from, to, new string) {
	m.p.t.Helper()
	m.lines(file, fn, from, to, false, new)
}

// lines 实现 through（inclusive 为 true）和 upTo。
func (m *moduleEditor) lines(file, fn, from, to string, inclusive bool, new string) {
	t := m.p.t
	t.Helper()
	name := m.path(file)
	fn, from, to, new = m.r.Replace(fn), m.r.Replace(from), m.r.Replace(to), m.r.Replace(new)
	text := m.p.read(name)
	require.Equal(t, 1, strings.Count(text, fn), "%s contains %q once", name, fn)
	start := strings.Index(text, fn)
	size := strings.Index(text[start:], "\n}\n")
	require.GreaterOrEqual(t, size, 0, "%s: %q ends with a closing brace", name, fn)
	body := text[start : start+size]
	require.Equal(t, 1, strings.Count(body, from), "%s: %q contains %q once", name, fn, from)
	i := strings.Index(body, from)
	j := strings.Index(body[i+len(from):], to)
	require.GreaterOrEqual(t, j, 0, "%s: %q contains %q after %q", name, fn, to, from)
	// 换成在 text 里的位置，再扩到整行
	j += start + i + len(from)
	i = start + strings.LastIndex(body[:i], "\n") + 1
	if inclusive {
		j += strings.Index(text[j:], "\n") + 1
	} else {
		j = strings.LastIndex(text[:j], "\n") + 1
	}
	require.Less(t, i, j, "%s: %q is on a later line than %q", name, to, from)
	m.p.write(name, text[:i]+new+text[j:])
}

// importIDB 给模块的文件 file 的 import 加上 idb：放在项目自己的那一组里，排在模块的 biz 包前面。
func (m *moduleEditor) importIDB(file string) {
	m.p.t.Helper()
	m.edit(file, bizImport, idbImport+bizImport)
}

// formatted 检查照文档改完的代码不用再 gofmt。
func (m *moduleEditor) formatted() {
	m.p.t.Helper()
	assert.Empty(m.p.t, run(m.p.t, m.p.dir, "gofmt", "-l", m.dir), "the code is formatted after the steps of the idb package doc")
}

// step1Data 是第 1 步，data/data.go：import 加 "context" 和 idb，加上常量 Tenancy（tenancy 是它的值，如 TenantDBs，
// how 是注释里对这种方式的说明）和接口 DB，Data 的字段 db、NewData 的参数 db 的类型换成 DB。
func (m *moduleEditor) step1Data(tenancy, how string) {
	m.p.t.Helper()
	const file = "data/data.go"
	m.edit(file, "import (\n\t\"time\"\n", "import (\n\t\"context\"\n\t\"time\"\n")
	// 这个文件还没有项目自己的那组导入，在最后另起一组
	m.edit(file, "\t\"github.com/qq1060656096/drugox/mcache\"\n)\n", "\t\"github.com/qq1060656096/drugox/mcache\"\n\n"+idbImport+")\n")
	m.edit(file, "// Data 是本模块各个仓储共用的数据源", `// Tenancy 是本模块的数据按租户分开的方式：`+how+`。
const Tenancy = idb.`+tenancy+`

// DB 是业务库，模块里是 idb.New(a.DB, Tenancy)。
type DB interface {
	Use(ctx context.Context, fn func(tx *gorm.DB) error) error
	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
}

// Data 是本模块各个仓储共用的数据源`)
	m.edit(file, "\tdb    *gorm.DB\n", "\tdb    DB\n")
	m.edit(file, "func NewData(db *gorm.DB, cache mcache.Cache) *Data {", "func NewData(db DB, cache mcache.Cache) *Data {")
}

// step2Repo 是第 2 步，data/product.go：import 加 idb，每个方法的读写放进 r.data.db.Use 的回调。
func (m *moduleEditor) step2Repo() {
	m.p.t.Helper()
	const file = "data/product.go"
	m.importIDB(file)

	// Save
	m.edit(file, "\tif err := r.data.db.WithContext(ctx).Create(&rec).Error; err != nil {\n",
		"\terr := r.data.db.Use(ctx, func(tx *gorm.DB) error { return tx.Create(&rec).Error })\n\tif err != nil {\n")

	// Update：从 db := r.data.db.WithContext(ctx) 到 rec, err := find(db, p.ID) 这一段
	m.through(file, "func (r *productRepo) Update(", "db := r.data.db.WithContext(ctx)", "rec, err := find(db, p.ID)", `	var rec record
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		// 用 map 只更新这几列；map 里写了 updated_at，gorm 就不会再用它自己的当前时间覆盖
		err := tx.Model(&record{}).Where("id = ?", p.ID).Updates(map[string]any{
			"name":        p.Name,
			"description": p.Description,
			"status":      p.Status,
			"updated_at":  now(),
		}).Error
		if err != nil {
			return fmt.Errorf("product: update %d: %w", p.ID, err)
		}
		// 读回整行，补上 CreatedAt，也用它判断记录是否存在：
		// MySQL 默认只统计值真正变了的行，RowsAffected 为 0 不一定是不存在
		rec, err = find(tx, p.ID)
		return err
	})
`)

	// FindByID：读缓存这一步认不出租户时，用 CacheError 换成 ErrUnknownTenant
	m.edit(file, `		return find(r.data.db.WithContext(ctx), id)
	})
	if err != nil {
		return nil, err
`, `		var rec record
		err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
			var err error
			rec, err = find(tx, id)
			return err
		})
		return rec, err
	})
	if err != nil {
		return nil, idb.CacheError(err)
`)

	// List：从 db := r.data.db.WithContext(ctx) 到 items := make([]*biz.Product, len(recs)) 的前一行
	m.upTo(file, "func (r *productRepo) List(", "db := r.data.db.WithContext(ctx)", "items := make([]*biz.Product, len(recs))", `	var total int64
	var recs []record
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		if err := tx.Model(&record{}).Count(&total).Error; err != nil {
			return fmt.Errorf("product: count: %w", err)
		}
		if err := tx.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error; err != nil {
			return fmt.Errorf("product: list: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
`)

	// Delete：从 res := r.data.db.WithContext(ctx).Delete(&record{}, id) 到 return r.forget(ctx, id) 的前一行
	m.upTo(file, "func (r *productRepo) Delete(", "res := r.data.db.WithContext(ctx).Delete(&record{}, id)", "return r.forget(ctx, id)", `	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		res := tx.Delete(&record{}, id)
		if res.Error != nil {
			return fmt.Errorf("product: delete %d: %w", id, res.Error)
		}
		if res.RowsAffected == 0 {
			return biz.ErrNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
`)

	// PurgeInactive（--with-job）：从 db := r.data.db.WithContext(ctx) 到 total += res.RowsAffected 这一段
	if m.job {
		m.through(file, "func (r *productRepo) PurgeInactive(", "db := r.data.db.WithContext(ctx)", "total += res.RowsAffected", `	inactive := func(tx *gorm.DB) *gorm.DB {
		return tx.Model(&record{}).Where("status = ? AND updated_at < ?", biz.StatusInactive, before)
	}
	var total int64
	for {
		var recs []record
		var deleted int64
		err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
			if err := inactive(tx).Order("id").Limit(batch).Find(&recs).Error; err != nil || len(recs) == 0 {
				return err
			}
			ids := make([]uint64, len(recs))
			for i, rec := range recs {
				ids[i] = rec.ID
			}
			// 带上条件再删：查出来之后又被重新启用的记录不删
			res := inactive(tx).Delete(&record{}, ids)
			deleted = res.RowsAffected
			return res.Error
		})
		if err != nil {
			return total, fmt.Errorf("product: purge inactive: %w", err)
		}
		total += deleted
`)
	}
}

// step3Module 是第 3 步，module.go：import 加 idb，库和缓存的 bin 随 data.Tenancy，命令加 --tenant-id，
// 任务（--with-job）用 Each 逐个租户执行。
func (m *moduleEditor) step3Module() {
	m.p.t.Helper()
	const file = "module.go"
	m.importIDB(file)
	m.edit(file, `cache, err := a.Cache.Bin("default")`, `cache, err := a.Cache.Bin(data.Tenancy.CacheBin())`)
	m.edit(file, `d := data.NewData(a.DB.MustDefault(), cache)`, `d := data.NewData(idb.New(a.DB, data.Tenancy), cache)`)
	m.edit(file, `			return []*cobra.Command{entry.Command(lctx, func() *service.ProductService { return svc })}
`, `			cmd := entry.Command(lctx, func() *service.ProductService { return svc })
			idb.Flags(lctx, cmd, data.Tenancy) // 加 --tenant-id
			return []*cobra.Command{cmd}
`)
	// Jobs：Run 的函数体整个放进 Each 的回调
	if m.job {
		m.through(file, "func Module() app.Module {", "Run: func(ctx context.Context) error {", "return nil", `				Run: func(ctx context.Context) error {
					return idb.New(a.DB, data.Tenancy).Each(ctx, func(ctx context.Context) error {
						reply, err := svc.PurgeInactiveProducts(ctx, &service.PurgeInactiveProductsRequest{})
						if err != nil {
							return err
						}
						a.Log.Channel("product").InfoContext(ctx, "inactive records purged", "count", reply.Deleted)
						return nil
					})
`)
	}
}

// step4Entry 是第 4 步，entry：各入口把 ErrUnknownTenant 转成自己的错误，命令从 --tenant-id 取租户放进 ctx。
func (m *moduleEditor) step4Entry() {
	m.p.t.Helper()
	// entry/cmd.go：create、get、list 三处的 ctx，cmdError 加一个分支
	m.importIDB("entry/cmd.go")
	m.editN("entry/cmd.go", 3, `			ctx := cmd.Context()
`, `			ctx, err := idb.CommandContext(cmd)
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

// step6Test 是第 6 步，data/product_test.go：idbtest 换成 idb/idbtest，Open、Cache 和 ctx 每一处都带上 Tenancy；
// TestRepoPurgeInactive（--with-job）里直接改库的那一句放进 Use。
func (m *moduleEditor) step6Test() {
	m.p.t.Helper()
	const file = "data/product_test.go"
	m.edit(file, `"`+demoModule+`/internal/infra/idbtest"`, `"`+demoModule+`/internal/infra/idb/idbtest"`)
	m.editAll(file, "idbtest.Open(t)", "idbtest.Open(t, Tenancy)")
	m.editAll(file, "idbtest.Cache(t)", "idbtest.Cache(t, Tenancy)")
	m.editAll(file, "ctx := t.Context()", "ctx := idbtest.Context(t, Tenancy)")
	if m.job {
		m.edit(file, "\t\"github.com/stretchr/testify/require\"\n", "\t\"github.com/stretchr/testify/require\"\n\t\"gorm.io/gorm\"\n")
		m.edit(file, `	require.NoError(t, db.WithContext(ctx).Model(&record{}).Where("id IN ?", ids[:4]).Update("updated_at", old).Error)
`, `	require.NoError(t, db.Use(ctx, func(tx *gorm.DB) error {
		return tx.Model(&record{}).Where("id IN ?", ids[:4]).Update("updated_at", old).Error
	}))
`)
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

// rowsStep2Record 是“改成 TenantRows”的第 2 步，data/product.go：record 加字段 TenantID，加上函数 rows。
func (m *moduleEditor) rowsStep2Record() {
	m.p.t.Helper()
	const file = "data/product.go"
	m.edit(file, "\tID          uint64    `json:\"id\"`\n", "\tID          uint64    `json:\"id\"`\n\tTenantID    string    `json:\"-\"`\n")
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
// PurgeInactive（--with-job）处理所有租户的行，删缓存时带上记录的租户。左边是做完 step2Repo 之后的写法。
func (m *moduleEditor) rowsStep3Queries() {
	m.p.t.Helper()
	const file = "data/product.go"
	m.edit(file, `tx.Model(&record{}).Where("id = ?", p.ID)`, `rows(tx).Where("id = ?", p.ID)`) // Update
	m.edit(file, `tx.Model(&record{}).Count(&total)`, `rows(tx).Count(&total)`)                 // List
	m.edit(file, `tx.Order("id DESC")`, `rows(tx).Order("id DESC")`)                            // List
	m.edit(file, `tx.Delete(&record{}, id)`, `rows(tx).Delete(&record{}, id)`)                  // Delete
	m.edit(file, `db.First(&rec, id)`, `rows(db).First(&rec, id)`)                              // find
	m.edit(file, "\terr := r.data.db.Use(ctx, func(tx *gorm.DB) error { return tx.Create(&rec).Error })\n", `	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		id, err := idb.TenantID(ctx)
		if err != nil {
			return err
		}
		rec.TenantID = id
		return tx.Create(&rec).Error
	})
`)
	if m.job {
		m.edit(file, "\t\"github.com/qq1060656096/drugox/mcache\"\n", "\t\"github.com/qq1060656096/drugox/mcache\"\n\t\"github.com/qq1060656096/drugox/mtenant\"\n")
		m.edit(file, `if err := r.forget(ctx, rec.ID); err != nil {`, `if err := r.forget(mtenant.WithID(ctx, rec.TenantID), rec.ID); err != nil {`)
	}
}

// rowsStep4Test 是“改成 TenantRows”的第 4 步：在 data/product_test.go 里加一个测试，用 idbtest.WithTenant 换租户，
// 检查一个租户读不到、改不了、删不了另一个租户的行。测试的代码文档里没有，是这里照文档的要求写的。
func (m *moduleEditor) rowsStep4Test() {
	m.p.t.Helper()
	const file = "data/product_test.go"
	m.p.write(m.path(file), m.read(file)+m.r.Replace(`
// TestTenantsKeepTheirRows 检查一个租户读不到、改不了、删不了另一个租户的行，ctx 里没有租户时不能新建。
func TestTenantsKeepTheirRows(t *testing.T) {
	_, db := idbtest.Open(t, Tenancy)
	repo := NewProductRepo(NewData(db, idbtest.Cache(t, Tenancy)))
	a, b := idbtest.WithTenant(t.Context(), "a"), idbtest.WithTenant(t.Context(), "b")

	mine, err := repo.Save(a, &biz.Product{Name: "Desk", Status: biz.StatusActive})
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
	_, err = repo.Save(t.Context(), &biz.Product{Name: "Nobody", Status: biz.StatusActive})
	require.Error(t, err, "no tenant in ctx")
}
`))
}
