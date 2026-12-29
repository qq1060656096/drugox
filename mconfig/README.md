# mconfig

`mconfig` 包读取 YAML 配置文件和 `.env`，展开配置里的 `${VAR}`，按段解码成各组件自己的配置结构体，并汇总校验错误。

```go
import "github.com/qq1060656096/drugox/mconfig"
```

本包不知道任何组件的存在：log、database、cache 等组件包只定义自己的 `Config` 结构体，由 app 包用 `Source.Decode` 把配置文件里对应的段解码进去。

## 特点

- **显式的环境变量引用**：只认 `${NAME}` 和 `${NAME:-默认值}`，其他 `$` 原样保留，密码里的 `$` 不会被误伤。
- **缺失变量一次报全**：引用了没设置的变量时，错误里列出所有缺失的变量名，不用改一个试一次。
- **先解析 YAML 再展开**：环境变量的值里有 `#`、`: ` 也不会破坏 YAML 结构。
- **严格解码**：配置里有、结构体里没有的字段直接报错，拼写错误在启动时就能发现。
- **校验汇总**：多个配置结构体一起校验，所有错误一次返回。

## 快速开始

`config.yaml`（提交到仓库，按环境变化的值和敏感值写成 `${VAR}`）：

```yaml
app:
  name: myshop
http:
  addr: "${HTTP_ADDR:-:8080}"   # 没设置 HTTP_ADDR 时用默认值
  shutdown_timeout: 30s
database:
  default:
    default:
      driver: mysql
      dsn: "${DB_DEFAULT_DSN}"  # 敏感值放在 .env 里
      max_open_conns: 100
```

`.env`（不提交，仓库的 `.gitignore` 已经忽略了它）：

```dotenv
DB_DEFAULT_DSN=root:secret@tcp(127.0.0.1:3306)/shop
```

代码：

```go
type HTTPConfig struct {
	Addr            string        `mapstructure:"addr"`
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
}

type DBConfig struct {
	Driver       string `mapstructure:"driver"`
	DSN          string `mapstructure:"dsn"`
	MaxOpenConns int    `mapstructure:"max_open_conns"`
}

func (c *DBConfig) Validate() error {
	if c.DSN == "" {
		return errors.New("database: dsn is required")
	}
	return nil
}

func loadConfig() error {
	src, err := mconfig.Load("config.yaml", mconfig.WithEnvFile(".env"))
	if err != nil {
		return err
	}

	// 先填默认值再解码，配置里没写的字段保持默认值
	httpCfg := HTTPConfig{ShutdownTimeout: 10 * time.Second}
	if err := src.Decode("http", &httpCfg); err != nil {
		return err
	}

	var db DBConfig
	if err := src.Decode("database.default.default", &db); err != nil {
		return err
	}

	return mconfig.Validate(&db)
}
```

## 环境变量

### 语法

配置文件里的字符串值（包括列表里的字符串）可以引用环境变量：

| 写法 | 含义 |
| --- | --- |
| `${NAME}` | 取变量 `NAME` 的值；没设置时报错，设置为空串时取空串 |
| `${NAME:-默认值}` | 变量没设置**或为空**时使用默认值 |
| `$$` | 字面量 `$` |
| 其他 `$` | 原样保留，如 `pa$word`、`$abc` |

- 变量名必须以字母或下划线开头，后面只能是字母、数字、下划线。
- 默认值按字面使用，不能包含 `}`；替换进来的值不会再次展开。
- 只展开值，不展开 key。
- 展开后的值都是字符串，解码时会自动转换成目标字段的类型（如 `"100"` 转成 `int`、`"30s"` 转成 `time.Duration`）。
- 含 `${...}` 的值建议加引号，和上面的例子保持一致。

引用了没设置、又没写默认值的变量时，`Load` 返回包装了 `ErrMissingEnv` 的错误，变量名去重后按字母排序：

```text
mconfig: missing environment variables: DB_PASSWORD, DB_USER
```

### 取值优先级

从高到低：

1. 进程环境变量（默认用 `os.LookupEnv`，可以用 `WithLookupEnv` 替换）；
2. `WithEnvFile` 指定的 `.env` 文件，文件不存在时忽略。

配置文件和 `.env` 的路径各自按当前工作目录解析，`.env` 不会去配置文件所在的目录找：在 `runner/` 下执行 `Load("/srv/app/config.yaml", WithEnvFile(".env"))` 读的是 `runner/.env`。两个文件不在工作目录下时都写绝对路径，或者用 `filepath.Join(filepath.Dir(file), ".env")` 拼出配置文件旁边的 `.env`。

`.env` 里的变量只用于展开 `${VAR}`，**不会写进进程环境变量**。本包也不会把 `DRUGOX_*` 之类的环境变量自动映射到配置 key，只支持显式的 `${VAR}`。

因此，要按环境改的值（包括密码等敏感值）都要在 `config.yaml` 里写成 `${VAR}` 或 `${VAR:-默认值}`；没写成 `${VAR}` 的值在所有环境都一样，要改只能改 `config.yaml`。

### .env 格式

```dotenv
# 注释行和空行会被忽略
KEY=VALUE
export KEY=VALUE
KEY=VALUE # 未加引号时，空白后面的 # 开始注释
KEY=a#b   # 值里前面不是空白的 # 原样保留，值为 a#b
KEY='原样保留，不处理转义，# 也是值的一部分'
KEY="支持 \n \r \t \" \\ 转义"
```

- 每个值只能写在一行里；同名变量以后出现的为准。
- 引号结束后只允许空白和 `#` 注释。
- 格式错误时返回的错误带文件名和行号，如 `mconfig: parse env file .env: line 2: missing "="`。

## key 约定

底层用 [viper](https://github.com/spf13/viper) 读取配置，viper 会把 key 统一转成小写，所以配置文件里的 key 约定都用**小写 snake_case**（如 `max_open_conns`），结构体字段用 `mapstructure` 标签对应：

```go
type Config struct {
	MaxOpenConns    int           `mapstructure:"max_open_conns"`
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
}
```

嵌套的 key 用 `.` 分隔，如 `database.default.default`。

## 解码

`Source.Decode(key, out)` 把 `key` 对应的配置段解码到 `out`（结构体指针、map 指针或标量指针都可以）：

```go
src.Decode("http", &httpCfg)                              // 一个段
src.Decode("database", &map[string]map[string]DBConfig{}) // 嵌套 map
src.Decode("database.default.default.dsn", &dsn)           // 单个值
src.Decode("", &fileCfg)                                  // 整个文件
```

- **严格模式**：配置里有、`out` 里没有的字段会报错，错误里列出未知的 key（如 `has invalid keys: max_open_conn`）。
- 错误以出错的配置路径开头，每个出错的地方一行，如 `database.default.default: mconfig: has invalid keys: max_open_conn`、`routing.regions.east.hosts[0]: mconfig: expected type 'string', got unconvertible type 'map[string]interface {}'`：映射的 key 用 `.` 连接，列表的下标在方括号里。
- 用空 key 解码整个文件时，结构体必须覆盖文件里的所有顶层 key。
- `time.Duration` 字段写成 `30s`、`5m` 这样带单位的字符串。没写单位的数字报错，`0` 除外，如 `http.read_timeout: mconfig: duration 30 has no unit, write it with one, such as 30s or 24h`；`${VAR}` 展开出来的也一样。
- 要解码的段不存在时 `out` 保持不变；段存在但缺少某些字段时，这些字段也保持原值。所以可以先在 `out` 里填好默认值再解码。

## 多个配置文件

`Load` 一次只读一个文件，本包没有内置的文件合并。需要多个文件时，每个文件调一次 `Load`，再从各自的 `Source` 解码。下面是两种常见用法。

### 按组件拆分

每个组件一个文件，文件的顶层就是该组件的字段：

```text
config/
├── app.yaml
├── database.yaml
└── cache.yaml
```

```go
var (
	appCfg   AppConfig
	dbCfg    DBConfig
	cacheCfg CacheConfig
)
files := []struct {
	path string
	out  any
}{
	{"config/app.yaml", &appCfg},
	{"config/database.yaml", &dbCfg},
	{"config/cache.yaml", &cacheCfg},
}
for _, f := range files {
	src, err := mconfig.Load(f.path, mconfig.WithEnvFile(".env"))
	if err != nil {
		return fmt.Errorf("%s: %w", f.path, err)
	}
	// 空 key 解码整个文件：文件里多写或拼错的 key 都会报错
	if err := src.Decode("", f.out); err != nil {
		return fmt.Errorf("%s: %w", f.path, err)
	}
}
return mconfig.Validate(&appCfg, &dbCfg, &cacheCfg)
```

所有文件共用同一个 `.env`。`ErrMissingEnv` 和 `Decode` 返回的错误里没有文件名，多文件时建议像上面这样自己加上；用 `%w` 包装后 `errors.Is` 仍然可用。

### 基础配置 + 环境覆盖

基础文件放所有环境共用的值，覆盖文件只写某个环境要改的值：

```text
config/
├── config.yaml        # 基础配置，必须存在
└── config.prod.yaml   # 生产环境覆盖，可以不存在
```

`config.yaml`：

```yaml
http:
  addr: ":8080"
  shutdown_timeout: 30s
  hosts: [localhost]
  tls:
    cert: dev.crt
    key: dev.key
```

`config.prod.yaml`：

```yaml
http:
  addr: ":80"
  hosts: [api.example.com]
  tls:
    cert: prod.crt
```

利用“`Decode` 不会改动配置里没写的字段”，按顺序把同一段从每个文件解码到同一个结构体，后面的文件就覆盖前面的：

```go
// loadLayers 按顺序加载配置文件：第一个是基础配置，必须存在；后面的是覆盖文件，不存在时跳过。
func loadLayers(files ...string) ([]*mconfig.Source, error) {
	var srcs []*mconfig.Source
	for i, file := range files {
		src, err := mconfig.Load(file, mconfig.WithEnvFile(".env"))
		if i > 0 && errors.Is(err, mconfig.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		srcs = append(srcs, src)
	}
	return srcs, nil
}

// decodeLayers 依次从每一层解码 key 对应的段，后面的层覆盖前面的。
func decodeLayers(srcs []*mconfig.Source, key string, out any) error {
	for _, src := range srcs {
		if err := src.Decode(key, out); err != nil {
			return err
		}
	}
	return nil
}
```

```go
srcs, err := loadLayers("config/config.yaml", "config/config."+os.Getenv("APP_ENV")+".yaml")
if err != nil {
	return err
}
var httpCfg HTTPConfig
if err := decodeLayers(srcs, "http", &httpCfg); err != nil {
	return err
}
// APP_ENV=prod 时：
//   addr             ":80"               来自 config.prod.yaml
//   shutdown_timeout 30s                 config.prod.yaml 没写，保留 config.yaml 的值
//   hosts            [api.example.com]   字符串切片整个替换，不会和 [localhost] 合并
//   tls.cert         "prod.crt"          嵌套结构体也按字段覆盖
//   tls.key          "dev.key"           保留 config.yaml 的值
```

覆盖规则取决于接收配置的 Go 类型：

| 目标类型 | 覆盖方式 |
| --- | --- |
| 结构体字段（含嵌套结构体） | 按字段覆盖，覆盖文件里没写的字段保留前一层的值 |
| 元素是字符串、数字等的切片 | 整个替换 |
| 元素是结构体的切片 | 长度按覆盖文件，但同一下标的元素接着前一层的值解码，覆盖文件里没写的字段会留下来：前一层是 `[{host: one, port: 1}]`、覆盖文件写 `[{host: prod}]` 时，结果是 `[{host: prod, port: 1}]` |
| map | 按 key 整个替换：覆盖文件里出现的 key，它的值从零值重新解码，前一层在这个 key 下的字段全部丢失；没出现的 key 保留 |

覆盖结构体切片时，每一项的字段都要写全，或者解码到一个新变量。

要按字段覆盖的段，请用结构体接收，或者直接解码到具体的 key。例如数据库连接写成 `map[string]DBConfig` 时，覆盖文件里只写 `database.default.max_open_conns` 会让 `default` 的 `driver`、`dsn` 变成空值；改成 `decodeLayers(srcs, "database.default", &dbCfg)` 就只覆盖 `max_open_conns`。

另外注意：

- 每个文件独立展开 `${VAR}`：覆盖文件里引用的变量没设置又没写默认值，即使基础文件里有同名配置，`Load` 也会报 `ErrMissingEnv`。
- 每一层解码都是严格模式，覆盖文件里拼错的 key 同样会报错。
- `Has`、`Keys` 只反映单个文件的内容，不是合并后的结果。

## 校验

配置结构体实现 `Validator` 接口后，用 `Validate` 一次校验多个结构体，所有错误用 `errors.Join` 合并返回，不会只报第一个：

```go
type Validator interface {
	Validate() error
}

err := mconfig.Validate(&httpCfg, &dbCfg, &cacheCfg)
```

值为 `nil` 的 `Validator`（包括 nil 指针）会被跳过，可选组件没启用时直接传进来即可。

## 错误处理

| 错误 | 场景 |
| --- | --- |
| `ErrNotFound` | 配置文件不存在 |
| `ErrMissingEnv` | 引用的环境变量没设置，也没写默认值 |

两者都是被包装后返回的，用 `errors.Is` 判断：

```go
src, err := mconfig.Load(file, mconfig.WithEnvFile(".env"))
switch {
case errors.Is(err, mconfig.ErrNotFound):
	// 配置文件不存在
case errors.Is(err, mconfig.ErrMissingEnv):
	// 缺少环境变量，err 里列出了变量名
case err != nil:
	// YAML 语法错误、.env 格式错误等
}
```

`Load`、`Decode`、`Expand`、`ParseEnv` 返回的错误都以 `mconfig:` 开头；`Validate` 原样合并各 `Validator` 返回的错误，不加前缀。

## API 一览

| 名称 | 说明 |
| --- | --- |
| `Load(file, opts...) (*Source, error)` | 读取 YAML 文件，加载 `.env`，展开 `${VAR}`，返回配置源 |
| `WithEnvFile(path) Option` | 指定 `.env` 文件，文件不存在时忽略；多次调用以最后一次为准 |
| `WithLookupEnv(fn) Option` | 替换读取进程环境变量的函数，默认 `os.LookupEnv`，主要用于测试 |
| `(*Source).Decode(key, out) error` | 严格解码 `key` 对应的段，空 key 表示整个文件 |
| `(*Source).Has(key) bool` | 报告 key 是否在配置里，嵌套 key 用 `.` 分隔 |
| `(*Source).Keys() []string` | 返回排好序的顶层 key |
| `(*Source).AllSettings() map[string]any` | 返回展开后的整个配置的副本，空的段也在里面（viper 的 `AllSettings` 会丢掉它们） |
| `(*Source).Viper() *viper.Viper` | 返回底层 viper 实例，供本包没覆盖到的场景兜底使用，不要修改它 |
| `Expand(s, lookup) (string, error)` | 展开单个字符串里的 `${VAR}`，规则和 `Load` 相同 |
| `ParseEnv(r) (map[string]string, error)` | 解析 `.env` 格式的内容 |
| `Validate(vs...) error` | 依次校验多个 `Validator`，合并返回所有错误 |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/mconfig
```

## 测试

```bash
go test ./mconfig/...
```

`example_test.go` 里的示例（`ExampleLoad`、`ExampleSource_Decode_strict`、`ExampleExpand`、`ExampleValidate`）会作为测试运行，输出和文档保持一致。测试数据在 `testdata/` 下，测试用的 env 文件叫 `app.env`，避免被 `.gitignore` 忽略。
