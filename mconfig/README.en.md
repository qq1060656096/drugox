# mconfig

[简体中文](README.md) | English

The `mconfig` package reads YAML configuration files and `.env`, expands `${VAR}` in the configuration, decodes it section by section into each component's own configuration struct, and aggregates validation errors.

```go
import "github.com/qq1060656096/drugox/mconfig"
```

This package knows nothing about any component: component packages such as log, database and cache only define their own `Config` structs, and the app package uses `Source.Decode` to decode the matching section of the configuration file into them.

## Features

- **Explicit environment variable references**: only `${NAME}` and `${NAME:-default value}` are recognized, and any other `$` is kept as is, so a `$` in a password is never mangled.
- **All missing variables reported at once**: when the configuration references variables that aren't set, the error lists all the missing variable names, so you don't have to fix one and retry.
- **Parse YAML first, then expand**: a `#` or `: ` in an environment variable's value can't break the YAML structure.
- **Strict decoding**: a field that is in the configuration but not in the struct is an error, so typos are caught at startup.
- **Aggregated validation**: several configuration structs are validated together, and all errors are returned at once.

## Quick start

`config.yaml` (committed to the repository; values that vary by environment, and sensitive values, are written as `${VAR}`):

```yaml
app:
  name: myshop
http:
  addr: "${HTTP_ADDR:-:8080}"   # uses the default value when HTTP_ADDR is not set
  shutdown_timeout: 30s
database:
  default:
    default:
      driver: mysql
      dsn: "${DB_DEFAULT_DSN}"  # sensitive values go in .env
      max_open_conns: 100
```

`.env` (not committed; the repository's `.gitignore` already ignores it):

```dotenv
DB_DEFAULT_DSN=root:secret@tcp(127.0.0.1:3306)/shop
```

Code:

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

	// fill in default values before decoding; fields not in the config keep their defaults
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

## Environment variables

### Syntax

String values in the configuration file (including strings in lists) can reference environment variables:

| Form | Meaning |
| --- | --- |
| `${NAME}` | The value of variable `NAME`; an error if it isn't set, and an empty string if it is set to an empty string |
| `${NAME:-default value}` | Uses the default value when the variable is unset **or empty** |
| `$$` | A literal `$` |
| Any other `$` | Kept as is, such as `pa$word` or `$abc` |

- A variable name must start with a letter or underscore, followed only by letters, digits and underscores.
- The default value is used literally and can't contain `}`; substituted values are not expanded again.
- Only values are expanded, not keys.
- Expanded values are all strings, and are converted automatically to the target field's type on decoding (such as `"100"` to `int` and `"30s"` to `time.Duration`).
- Quote values that contain `${...}`, as in the examples above.

When the configuration references a variable that is not set and has no default value, `Load` returns an error wrapping `ErrMissingEnv`, with variable names deduplicated and sorted alphabetically:

```text
mconfig: missing environment variables: DB_PASSWORD, DB_USER
```

### Precedence

From highest to lowest:

1. Process environment variables (`os.LookupEnv` by default, replaceable with `WithLookupEnv`);
2. The `.env` file given by `WithEnvFile`, ignored if the file doesn't exist.

The paths of the config file and of `.env` are each resolved against the current working directory; `.env` is not looked up next to the config file: `Load("/srv/app/config.yaml", WithEnvFile(".env"))` run in `runner/` reads `runner/.env`. When the files are not in the working directory, give both as absolute paths, or build the `.env` next to the config file with `filepath.Join(filepath.Dir(file), ".env")`.

Variables in `.env` are only used to expand `${VAR}` and are **not written into the process environment**. This package also never maps environment variables such as `DRUGOX_*` to configuration keys automatically; only explicit `${VAR}` is supported.

So any value that should change per environment (including sensitive values such as passwords) must be written as `${VAR}` or `${VAR:-default value}` in `config.yaml`; a value not written as `${VAR}` is the same in every environment and can only be changed by editing `config.yaml`.

### .env format

```dotenv
# comment lines and blank lines are ignored
KEY=VALUE
export KEY=VALUE
KEY=VALUE # when unquoted, a # after whitespace starts a comment
KEY=a#b   # a # not preceded by whitespace is kept as is; the value is a#b
KEY='kept as is, no escape processing, and # is part of the value too'
KEY="supports \n \r \t \" \\ escapes"
```

- Each value must be on a single line; when a variable appears more than once, the later one wins.
- After a closing quote only whitespace and a `#` comment are allowed.
- Format errors are returned with the file name and line number, such as `mconfig: parse env file .env: line 2: missing "="`.

## Key conventions

[viper](https://github.com/spf13/viper) is used underneath to read the configuration, and viper lowercases all keys, so keys in configuration files use **lowercase snake_case** (such as `max_open_conns`), and struct fields map to them with `mapstructure` tags:

```go
type Config struct {
	MaxOpenConns    int           `mapstructure:"max_open_conns"`
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
}
```

Nested keys are separated by `.`, such as `database.default.default`.

## Decoding

`Source.Decode(key, out)` decodes the configuration section at `key` into `out` (a pointer to a struct, a map or a scalar all work):

```go
src.Decode("http", &httpCfg)                              // one section
src.Decode("database", &map[string]map[string]DBConfig{}) // nested map
src.Decode("database.default.default.dsn", &dsn)           // a single value
src.Decode("", &fileCfg)                                  // the whole file
```

- **Strict mode**: fields that are in the configuration but not in `out` are an error, and the error lists the unknown keys (such as `has invalid keys: max_open_conn`).
- Errors start with the configuration path that failed, one line per failure, such as `database.default.default: mconfig: has invalid keys: max_open_conn` and `database.tenant.cluster_1.db_names[0]: mconfig: expected type 'string', got unconvertible type 'map[string]interface {}'`: map keys are joined with `.`, and list indexes stay in brackets.
- When decoding the whole file with an empty key, the struct must cover all top-level keys in the file.
- `time.Duration` fields accept strings such as `"30s"` and `"5m"`.
- When the section to decode doesn't exist, `out` is left unchanged; when the section exists but lacks some fields, those fields also keep their values. So you can fill in default values in `out` before decoding.

## Multiple configuration files

`Load` reads one file at a time, and this package has no built-in file merging. When you need several files, call `Load` once per file and decode from each `Source`. Two common patterns follow.

### Split by component

One file per component, with the file's top level being that component's fields:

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
	// an empty key decodes the whole file: extra or misspelled keys in the file are errors
	if err := src.Decode("", f.out); err != nil {
		return fmt.Errorf("%s: %w", f.path, err)
	}
}
return mconfig.Validate(&appCfg, &dbCfg, &cacheCfg)
```

All files share the same `.env`. The errors from `ErrMissingEnv` and `Decode` don't contain the file name, so with several files add it yourself as above; after wrapping with `%w`, `errors.Is` still works.

### Base configuration + environment overrides

The base file holds values shared by all environments, and an override file contains only the values to change for one environment:

```text
config/
├── config.yaml        # base configuration, must exist
└── config.prod.yaml   # production overrides, may be absent
```

`config.yaml`:

```yaml
http:
  addr: ":8080"
  shutdown_timeout: 30s
  hosts: [localhost]
  tls:
    cert: dev.crt
    key: dev.key
```

`config.prod.yaml`:

```yaml
http:
  addr: ":80"
  hosts: [api.example.com]
  tls:
    cert: prod.crt
```

Relying on "`Decode` doesn't touch fields not written in the configuration", decode the same section from each file into the same struct in order, and later files override earlier ones:

```go
// loadLayers loads configuration files in order: the first is the base configuration and must exist; the rest are override files and are skipped if absent.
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

// decodeLayers decodes the section at key from each layer in turn, with later layers overriding earlier ones.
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
// with APP_ENV=prod:
//   addr             ":80"               from config.prod.yaml
//   shutdown_timeout 30s                 not in config.prod.yaml, so config.yaml's value is kept
//   hosts            [api.example.com]   the slice is replaced whole, not merged with [localhost]
//   tls.cert         "prod.crt"          nested structs are also overridden field by field
//   tls.key          "dev.key"           config.yaml's value is kept
```

The override rules depend on the Go type receiving the configuration:

| Target type | How it is overridden |
| --- | --- |
| Struct fields (including nested structs) | Overridden field by field; fields not in the override file keep the previous layer's values |
| Slice | Replaced whole |
| map | Replaced whole per key: for a key that appears in the override file, its value is decoded again from the zero value, so all fields of the previous layer under that key are lost; keys that don't appear are kept |

So for sections that should be overridden field by field, receive them in a struct, or decode directly into a specific key. For example, if database connections are written as `map[string]DBConfig`, an override file that sets only `database.default.max_open_conns` turns `default`'s `driver` and `dsn` into empty values; changing to `decodeLayers(srcs, "database.default", &dbCfg)` overrides only `max_open_conns`.

Also note:

- Each file expands `${VAR}` independently: if the override file references a variable that is not set and has no default value, `Load` reports `ErrMissingEnv` even when the base file has a configuration of the same name.
- Every layer decodes in strict mode, so a misspelled key in an override file is also an error.
- `Has` and `Keys` reflect only a single file's contents, not the merged result.

## Validation

Once a configuration struct implements the `Validator` interface, use `Validate` to validate several structs at once; all errors are merged with `errors.Join` and returned, rather than only the first:

```go
type Validator interface {
	Validate() error
}

err := mconfig.Validate(&httpCfg, &dbCfg, &cacheCfg)
```

A `Validator` whose value is `nil` (including a nil pointer) is skipped, so you can pass optional components straight in when they aren't enabled.

## Error handling

| Error | Scenario |
| --- | --- |
| `ErrNotFound` | The configuration file doesn't exist |
| `ErrMissingEnv` | A referenced environment variable is not set and has no default value |

Both are returned wrapped; check them with `errors.Is`:

```go
src, err := mconfig.Load(file, mconfig.WithEnvFile(".env"))
switch {
case errors.Is(err, mconfig.ErrNotFound):
	// the configuration file doesn't exist
case errors.Is(err, mconfig.ErrMissingEnv):
	// missing environment variables; err lists the variable names
case err != nil:
	// YAML syntax error, .env format error, and so on
}
```

Errors returned by `Load`, `Decode`, `Expand` and `ParseEnv` all start with `mconfig:`; `Validate` merges the errors returned by each `Validator` as they are, without a prefix.

## API overview

| Name | Description |
| --- | --- |
| `Load(file, opts...) (*Source, error)` | Reads a YAML file, loads `.env`, expands `${VAR}`, and returns the configuration source |
| `WithEnvFile(path) Option` | Specifies the `.env` file, ignored if the file doesn't exist; when called several times the last one wins |
| `WithLookupEnv(fn) Option` | Replaces the function that reads process environment variables, `os.LookupEnv` by default; mainly for tests |
| `(*Source).Decode(key, out) error` | Strictly decodes the section at `key`; an empty key means the whole file |
| `(*Source).Has(key) bool` | Reports whether a key is in the configuration; nested keys are separated by `.` |
| `(*Source).Keys() []string` | Returns the sorted top-level keys |
| `(*Source).AllSettings() map[string]any` | Returns a copy of the whole expanded config, empty sections included (viper's `AllSettings` drops them) |
| `(*Source).Viper() *viper.Viper` | Returns the underlying viper instance, as a fallback for cases this package doesn't cover; don't modify it |
| `Expand(s, lookup) (string, error)` | Expands `${VAR}` in a single string, with the same rules as `Load` |
| `ParseEnv(r) (map[string]string, error)` | Parses content in `.env` format |
| `Validate(vs...) error` | Validates several `Validator`s in turn and returns all errors merged |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/mconfig
```

## Tests

```bash
go test ./config/...
```

The examples in `example_test.go` (`ExampleLoad`, `ExampleSource_Decode_strict`, `ExampleExpand`, `ExampleValidate`) run as tests, so the output stays consistent with the documentation. Test data is under `testdata/`, and the env file used by tests is named `app.env` so that `.gitignore` doesn't ignore it.
