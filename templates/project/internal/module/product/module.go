// Package product 是一个业务模块：记录的增删改查和分页，入口见 entry 包，用到业务库、缓存和多语言。
// 它由 go tool drugox module new 生成，之后就是项目自己的代码，可以随意修改；以后再生成别的模块不会改动它。
//
// 模块内参考 Kratos 分层，依赖方向是 entry → service → biz ← data：
//
//	entry    入口层：HTTP 接口、命令行子命令等（见 entry 包），把调用方的输入转成 service 的请求，按调用方的方式输出
//	service  应用层：ProductService，方法如 CreateProduct 收 *CreateProductRequest、返回 *CreateProductReply；
//	         校验请求，转成 biz.Product 调用 ProductUsecase；不知道是谁在调用
//	biz      领域对象 Product、存取接口 ProductRepo、业务规则 ProductUsecase；不依赖 HTTP、数据库和缓存
//	data     Data（业务库和缓存）和 ProductRepo 的实现 productRepo：通过 internal/infra/bizdb 读写表 products，详情读缓存
//
// 各层的类型和构造函数照 Kratos 命名：NewData、NewProductRepo、NewProductUsecase、NewProductService。
// 本包只负责组装：Boot 里按 data → biz → service 创建，app.Module 的其他字段注册各个入口。
// 数据怎么按租户分开由 data.Tenancy 决定，见 data 包。表结构写在项目迁移目录里模块是 product 的迁移文件中，
// 由应用的 migrate up 执行（make init）。
package product

import (
	"context"
	"embed"
	"errors"
	"io/fs"

	//drugox:if http
	"github.com/go-chi/chi/v5"
	//drugox:end
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"
	//drugox:if job
	"github.com/qq1060656096/drugox/mjob"
	//drugox:end

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/data"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/entry"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/service"
)

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文本也写在这里）。
//
//go:embed translations
var translations embed.FS

//drugox:if queue

// 队列里的名字，和 config/config.yaml 的 queue 段一一对应，make init 建出 topic 和消费组。
// 新建记录后发一条新建事件，本模块的消费组处理它。服务（make run）只发送；消费者另开进程运行（make consumer），
// 没运行时事件积压在队列里。事件带着发送时 ctx 里的租户 ID，消费者处理时 ctx 里是同一个租户。
const (
	connection   = "main"            // queue 段里的连接
	producer     = "product"         // 发送新建事件的生产者
	topicCreated = "product.created" // 新建事件，key 是记录 ID
	groupAudit   = "product.audit"   // 处理新建事件的消费组
)

//drugox:end

// Module 返回 product 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var svc *service.ProductService
	return app.Module{
		Name:         "product",
		Requires:     []string{}, // 依赖的模块名，被依赖的模块要在 main.go 里注册在前面
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			//drugox:if queue
			if a.DB == nil || a.Cache == nil || a.Queue == nil {
				return errors.New("product: database, cache and queue must be configured (see config/config.yaml)")
			}
			//drugox:else
			// if a.DB == nil || a.Cache == nil {
			// 	return errors.New("product: database and cache must be configured (see config/config.yaml)")
			// }
			//drugox:end
			// 缓存详情用的 bin 随 Tenancy：分租户时按租户隔离，见 bizdb.Tenancy.CacheBin
			cache, err := a.Cache.Bin(data.Tenancy.CacheBin())
			if err != nil {
				return err
			}
			//drugox:if queue
			p, err := a.Queue.MustConnection(connection).Producer(producer)
			if err != nil {
				return err
			}
			//drugox:end
			d := data.NewData(bizdb.New(a.DB, data.Tenancy), cache)
			uc := biz.NewProductUsecase(data.NewProductRepo(d))
			//drugox:if queue
			svc = service.NewProductService(uc, service.WithEvents(p, topicCreated))
			//drugox:else
			// svc = service.NewProductService(uc)
			//drugox:end
			return nil
		},
		//drugox:if http
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
		//drugox:end
		// 构造命令时还没有 Boot，svc 是 nil，交给命令的是取 svc 的函数，执行命令时 Boot 已经创建好 svc
		Commands: func(lctx context.Context, _ *app.App) []*cobra.Command {
			cmd := entry.Command(lctx, func() *service.ProductService { return svc })
			bizdb.Flags(lctx, cmd, data.Tenancy) // 分租户时加 --tenant-id
			return []*cobra.Command{cmd}
		},
		//drugox:if queue
		// Consumers 在 Boot 之前调用，处理消息时应用已经 Boot，那时再取 svc
		Consumers: func(a *app.App) []app.Consumer {
			c := entry.NewConsumer(a.Log.Channel("product"), func() *service.ProductService { return svc })
			return []app.Consumer{
				{Connection: connection, GroupID: groupAudit, Handler: c.ProductCreated},
			}
		},
		//drugox:end
		//drugox:if job
		// Jobs 是后台任务，用 go run ./cmd/app job run product:<任务名> 执行一次，定时执行交给 crontab 或 K8s CronJob。
		// Run 在应用 Boot 之后执行，那时 svc 已经创建好
		Jobs: func(a *app.App) []mjob.Job {
			return []mjob.Job{{
				Name:        "purge_inactive",
				Description: "Delete the records that have been inactive for more than 30 days, in batches",
				Run: func(ctx context.Context) error {
					reply, err := svc.PurgeInactiveProducts(ctx, &service.PurgeInactiveProductsRequest{})
					if err != nil {
						return err
					}
					a.Log.Channel("product").InfoContext(ctx, "inactive records purged", "count", reply.Deleted)
					return nil
				},
			}}
		},
		//drugox:end
	}
}
