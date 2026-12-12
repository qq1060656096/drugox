// Package mvalid 按结构体的 validate 标签校验数据，提示语多语言。它不依赖 HTTP：
// HTTP 处理器、命令行、队列消费者、常驻任务都可以用它校验输入，
// 校验失败返回 *Error，由各入口决定怎么输出（mhttpx.WriteError 写成 422 和字段错误列表）。
//
// 校验用 go-playground/validator，字段名用 json 标签名，嵌套字段如 author.name、items[0].sku：
//
//	type CreateArticleInput struct {
//		Title  string   `json:"title" validate:"required,max=200"`
//		Email  string   `json:"email" validate:"omitempty,email"`
//		Status string   `json:"status" validate:"omitempty,oneof=draft published"`
//		Tags   []string `json:"tags" validate:"max=5,dive,min=1"`
//	}
//
//	if err := mvalid.Validate(ctx, in); err != nil {
//		return err // *mvalid.Error：Fields 是每个没通过的字段，提示语已用 ctx 里的语言翻译
//	}
//
// # 和 Drupal 的对应关系
//
//	Drupal                                    mvalid
//	字段约束（Constraint）、$entity->validate()  validate 标签、Validate
//	ConstraintViolationList                   *Error 的 Fields
//	ConstraintViolation 的属性路径和提示语    FieldError 的 Field、Message
//	Constraint 插件                           Validator().RegisterValidation
//
// Drupal 的约束挂在实体字段上，保存实体前校验；这里的规则写在入口的输入结构体上，
// 由应用层（模块的 service）在调用业务逻辑前校验，所以各个入口的输入都经过同样的规则。
//
// # 自定义规则
//
// Validator 返回共享的 *validator.Validate，在启动时注册规则：
//
//	err := mvalid.Validator().RegisterValidation("slug", func(fl validator.FieldLevel) bool {
//		return slugRE.MatchString(fl.Field().String())
//	})
//
// 自定义规则的提示语是 "{{.Field}} is invalid"。
//
// # 提示语的翻译
//
// 提示语按规则（required、email、url、uuid、min、max、len、gte、lte、gt、lt、oneof、numeric、
// alphanum、datetime）用 mlang.T 翻译，min、max 等规则对字符串、集合、数值各有一条提示语。
// 原文是英文，模板数据 Field 是字段名，Param 是规则参数：
//
//	["{{.Field}} is required"]
//	other = "{{.Field}} 不能为空"
//
// mvalid 自带中文翻译，用 TranslationsFS 取，要在模块和项目的翻译之前加载
// （app 包已经按这个顺序加载）。提示语的语言由 ctx 决定：HTTP 请求里要先经过
// mlang.Translator.Middleware，其他入口用 mlang.WithTranslator 放进 ctx；ctx 里没有 Translator 时是英文原文。
package mvalid
