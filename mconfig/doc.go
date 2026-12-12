// Package mconfig 读取 YAML 配置文件和 .env，展开配置里的 ${VAR}，
// 按段解码成各组件自己的配置结构体，并汇总校验错误。
//
// 本包不知道任何组件的存在：log、database、cache 等组件包只定义自己的 Config 结构体，
// 由 app 包用 Source.Decode 把配置文件的对应段解码进去。
//
// # 基本用法
//
//	src, err := mconfig.Load("config.yaml", mconfig.WithEnvFile(".env"))
//	if err != nil {
//		return err
//	}
//	var db database.Config
//	if err := src.Decode("database", &db); err != nil {
//		return err
//	}
//	if err := mconfig.Validate(&db); err != nil {
//		return err
//	}
//
// # 环境变量
//
// 配置文件里的字符串值（包括列表里的字符串）可以引用环境变量，只认两种写法：
//
//	${NAME}             取变量 NAME 的值，没设置时报错
//	${NAME:-默认值}     变量没设置或为空时使用默认值
//	$$                  字面量 $
//
// 其他 $ 原样保留，比如密码里的 "pa$word"、"$abc" 都不会被当成变量。
// 默认值按字面使用，不能包含 }；替换进来的值不会再次展开。
// 引用了没设置、又没写默认值的变量时，Load 一次列出所有缺失的变量名，
// 返回的错误包装了 ErrMissingEnv。
//
// 展开发生在 YAML 解析之后，并且只作用于字符串值，所以环境变量的值里有 #、": "
// 这类字符也不会破坏 YAML 结构；key 不会被展开。展开后的值都是字符串，
// 解码时会自动转换成目标字段的类型（如 "100" 转成 int）。
//
// 变量取值的优先级从高到低：
//
//  1. 进程环境变量（默认用 os.LookupEnv，可以用 WithLookupEnv 替换）；
//  2. WithEnvFile 指定的 .env 文件，文件不存在时忽略。
//
// .env 里的变量只用于展开 ${VAR}，不会写进进程环境变量。
// 本包不会把 DRUGOX_* 之类的环境变量自动映射到配置 key，只支持显式的 ${VAR}。
//
// 和 Drupal 的对应关系：提交的 config.yaml 对应 settings.php；不提交的 .env 起
// settings.local.php 的作用，但范围更小：settings.local.php 可以覆盖任意设置，
// .env 只能给 config.yaml 里写成 ${VAR} 的值提供取值。所以要按环境改的值
// （包括密码等敏感值）都在 config.yaml 里写成 ${VAR} 或 ${VAR:-默认值}；
// 没写成 ${VAR} 的值在所有环境都一样，要改只能改 config.yaml。
//
// # key 约定
//
// 底层用 viper 读取配置，viper 会把 key 统一转成小写，所以配置文件里的 key
// 约定都用小写 snake_case，如 max_open_conns。结构体字段用 mapstructure 标签对应：
//
//	type Config struct {
//		MaxOpenConns    int           `mapstructure:"max_open_conns"`
//		ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
//	}
//
// # 严格解码
//
// Source.Decode 是严格模式：配置里有、结构体里没有的字段会报错，用来发现拼写错误。
// 用空 key 解码整个文件时，结构体必须覆盖文件里的所有顶层 key。
// time.Duration 字段支持 "30s"、"5m" 这样的字符串。
// 要解码的段不存在时，目标结构体保持不变，可以先填好默认值再解码。
//
// # 校验
//
// 配置结构体实现 Validator 接口后，可以用 Validate 一次校验多个结构体，
// 所有错误用 errors.Join 合并返回，不会只报第一个。
package mconfig
