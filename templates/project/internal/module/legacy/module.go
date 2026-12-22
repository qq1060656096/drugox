// Package legacy 是接入老系统的示例里模拟的老系统：一个已有的积分接口，读者还一本书加 10 分。
// 数据在内存里，重启后清空。老系统往 Kafka 写还书消息的那一半用 Kafka 自带的命令行模拟，不在这里。
//
// 它只为了让示例能单独跑起来，loanpoints 模块经 HTTP 调用它，不导入它的代码。接真实的老系统时，
// 删掉这个目录和 cmd/app/main.go 里的 legacy.Module()，把 loanpoints.url 改成真实接口的地址。
package legacy

import (
	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/project/internal/module/legacy/entry"
	"github.com/qq1060656096/drugox/templates/project/internal/module/legacy/service"
)

// Module 返回 legacy 模块。
func Module() app.Module {
	return app.Module{
		Name: "legacy",
		Routes: func(r chi.Router, _ *app.App) {
			entry.NewHTTP(service.NewPointService()).Routes(r)
		},
	}
}
