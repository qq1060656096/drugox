// Package biz 是馆藏的业务层（对应 Kratos 的 biz）：业务对象 Book 和造它的工厂 NewBook、各方法的参数
// （RegisterBookParams 等）、ISBN 的规范化和校验、存取接口 BookRepo 和业务规则 BookUsecase。
// 校验、整理、默认值和算出来的初值都在这一层。不依赖 HTTP 和数据库。
package biz
