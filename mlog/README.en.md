# mlog

[简体中文](README.md) | English

The `mlog` package logs with the standard library's `log/slog` and follows Drupal's logger channel design: you get a logger per channel, one log record is written to several outputs (console, file, ...) at once, and each output has its own level and format. Request fields (`request_id`, `x-tenant-id` and so on) put into ctx are added to every log record automatically.

```go
import "github.com/qq1060656096/drugox/mlog"
```

The logger you get is the standard library's `*slog.Logger`, so business code doesn't depend on this package's types. Output drivers are registered the way `database/sql` does it, and two are built in:

| Driver | Default format | Purpose |
| --- | --- | --- |
| `console` | text | Writes to standard output or standard error; for development, or in containers where a log collector takes over |
| `file` | json | Writes to a file, rotated by size, with old files compressed and cleaned up automatically |

## Features

- **It is just slog**: `Channel` returns a `*slog.Logger`, used exactly like the standard library; any third-party library that accepts a `*slog.Logger` or `slog.Handler` works directly.
- **Separated by channel**: `l.Channel("order")` adds `channel=order` to log records, and the same channel name reuses the same instance.
- **Multiple outputs**: a log record goes to all outputs; each output has its own level, format and whether to record the source file and line, and `priority` decides the order.
- **Request fields added automatically**: `WithAttrs` puts `request_id`, `x-tenant-id` and so on into ctx, and every log record made with that ctx carries them, with no need to pass them by hand each time.
- **Structured errors and panics**: `Err` and `Recovered` record the error type and the panic's call stack as separate fields, for easy searching and alerting.
- **Logs are never silently lost**: when one output fails to write, the other outputs still write, and the record is written to standard output together with the failure reason.
- **No infinite recursion**: when an output logs while handling a log record, nesting stops beyond 5 levels.
- **All configuration errors reported at once**: all configuration errors are returned together with `errors.Join`, each with its configuration path.

## Quick start

`config.yaml`:

```yaml
log:
  level: info                    # global default level
  outputs:
    - driver: console
      format: text
    - driver: file
      level: warn                # the file records only warn and above
      path: runtime/logs/app.log # file driver option: path of the log file
```

Code:

```go
import (
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mlog"
)

func newLogger(src *mconfig.Source) (*mlog.Logger, error) {
	var cfg mlog.Config
	if err := src.Decode("log", &cfg); err != nil {
		return nil, err
	}
	return mlog.New(cfg) // New validates the config first
}
```

Usage:

```go
l, err := newLogger(src)
if err != nil {
	return err
}
defer l.Close() // close outputs such as files

orderLog := l.Channel("order") // get it once during startup wiring and reuse it
orderLog.Info("order created", "id", 42)
// time=... level=INFO msg="order created" channel=order id=42

// put request-related fields into ctx, and pass ctx with the *Context methods when logging
ctx = mlog.WithAttrs(ctx, slog.String("request_id", "req-1"))
orderLog.InfoContext(ctx, "order paid", "id", 42)
// time=... level=INFO msg="order paid" channel=order id=42 request_id=req-1
```

`Logger` and the loggers it returns are both safe for concurrent use.

## Configuration

```go
type Config struct {
	Level   string         `mapstructure:"level"`
	Outputs []OutputConfig `mapstructure:"outputs"`
}

type OutputConfig struct {
	Driver    string         `mapstructure:"driver"`
	Level     string         `mapstructure:"level"`
	Format    string         `mapstructure:"format"`
	AddSource bool           `mapstructure:"add_source"`
	Priority  int            `mapstructure:"priority"`
	Options   map[string]any `mapstructure:",remain"` // the remaining keys, passed to the driver
}
```

| Field | Description |
| --- | --- |
| `level` | Global default level, `info` by default; see [Levels](#levels) for the syntax |
| `outputs` | Required, at least one output; every output receives the logs of all channels |
| `outputs[].driver` | Required; the driver name, which must already be registered |
| `outputs[].level` | This output's own level; the global `level` is used when omitted |
| `outputs[].format` | `text` or `json`; when omitted the driver decides: console defaults to text, file defaults to json |
| `outputs[].add_source` | When true, records the source file and line that called the log method (the `source` field); false by default |
| `outputs[].priority` | Execution order: larger numbers run first, 0 by default, and ties follow the configuration order |
| `outputs[].<other>` | Keys other than the above are the driver's own options; see [Drivers](#drivers). Options the driver doesn't recognize make `New` return an error |

Full configuration:

```yaml
log:
  level: info
  outputs:
    - driver: console
      format: text
      priority: 10
      stream: stdout
    - driver: file
      level: warn
      format: json
      add_source: true
      path: runtime/logs/app.log
      max_size: 100
      max_backups: 10
      max_age: 30
      compress: true
```

`Config.Validate` validates levels, `driver` and `format`, and returns all errors at once, each with its configuration path:

```text
mlog: invalid level: level "verbose"
mlog: unknown driver: outputs[0].driver "syslog"
mlog: invalid level: outputs[1].level "notice"
mlog: invalid format: outputs[1].format "xml"
```

`New` calls `Validate` first. `Config` implements `mconfig.Validator`, so it can also be validated together with other components' configuration using `mconfig.Validate`, reporting the errors of all components at once. Driver options are validated by the driver when `New` creates the output, and the error carries the output's position, such as `mlog: outputs[1] (file): path is required`. If creating an output fails, `New` closes the outputs already created before returning.

## Levels

Only the 4 slog levels are used:

| Config | Code | In logs |
| --- | --- | --- |
| `debug` | `slog.LevelDebug` | `DEBUG` |
| `info` | `slog.LevelInfo` | `INFO` |
| `warn` (`warning` also works) | `slog.LevelWarn` | `WARN` |
| `error` | `slog.LevelError` | `ERROR` |

- In configuration, case doesn't matter and an offset is allowed, such as `info+2` or `error-1`; in logs it is written as slog does, such as `INFO+2` or `ERROR+4`.
- Drupal's (RFC 5424) `notice`, `critical`, `alert` and `emergency` are not provided; writing them in the configuration gives `ErrInvalidLevel`.
- The global `level` is only the default for outputs that don't set `level`, and an output's level can be lower: with global `info` and an output set to `debug`, debug logs are written to that output.

## Channels

```go
orderLog := l.Channel("order")
orderLog.Info("order created", "id", 42) // ... channel=order id=42
```

- `Channel` returns a `*slog.Logger`, and the same channel name always returns the same instance.
- As in Drupal, channels don't configure their own outputs: every output receives the logs of all channels, distinguished by the `channel` field.
- `l.Slog()` returns the root logger without a `channel` field; `l.Handler()` returns the root handler, which can be handed to third-party libraries that accept a `slog.Handler`.

## Request fields

`WithAttrs` puts fields into ctx, and every log record made with that ctx carries them:

```go
ctx = mlog.WithAttrs(ctx, slog.String("request_id", "req-1"))
ctx = mlog.WithAttrs(ctx, slog.String("x-tenant-id", "acme")) // appends, doesn't override

orderLog.InfoContext(ctx, "order paid", "id", 42)
// ... msg="order paid" channel=order id=42 request_id=req-1 x-tenant-id=acme

orderLog.Info("order paid", "id", 42) // ctx not passed: the fields are lost, with no error
// ... msg="order paid" channel=order id=42
```

- Only the `*Context` family of methods (`InfoContext`, `ErrorContext`, `Log` and so on) hand ctx to the handler, so you must pass ctx when logging to include the fields in it. Enable `sloglint` in golangci-lint with `context: scope`, so that using a method without ctx such as `Info` is reported when a ctx is in scope (including `*http.Request`).
- Calling `WithAttrs` several times appends; fields with the same name appear repeatedly and don't override each other.
- Fields from ctx are written after the fields passed at call time; after opening a group with `WithGroup`, they are placed in the group just like the fields passed at call time.
- For goroutines that keep running after the request ends, use `context.WithoutCancel(ctx)`, which keeps the fields without being canceled with the request; don't swap it for `context.Background()`.
- `AttrsFromContext(ctx)` returns the fields in ctx (a copy).

Corresponding to Drupal attaching uid, ip, request_uri and referer to every log record, put the request fields into ctx in HTTP middleware; once authentication identifies the user, add `user_id` the same way:

```go
func RequestAttrs(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := mlog.WithAttrs(r.Context(),
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path), // without query parameters, to avoid writing sensitive values such as tokens into logs
			slog.String("ip", clientIP(r)),  // clientIP is implemented by the application
		)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
```

Once the `mtenant` package identifies the tenant, add `x-tenant-id` with `mtenant.OnResolved`:

```go
mtenant.Middleware(resolvers, mtenant.OnResolved(func(ctx context.Context, id string) context.Context {
	return mlog.WithAttrs(ctx, slog.String(mtenant.Key, id))
}))
```

## Logging errors and panics

`Err` and `Recovered` return fields for logging errors and panics, corresponding to Drupal's `Error::logException()`.

```go
orderLog.ErrorContext(ctx, "load order failed", mlog.Err(err))
// text: ... error.msg="load: open a.txt: no such file or directory" error.type=*fs.PathError
// json: {..., "error":{"msg":"load: open a.txt: no such file or directory","type":"*fs.PathError"}}
```

- `error.type` is the type of the error, for easy searching and alerting by type. Outer layers wrapped with `fmt.Errorf` and a single `%w` only add context, so `type` skips those layers and takes the type of the wrapped error.
- When `err` is nil an empty field is returned, and no `error` appears in the log.

```go
defer func() {
	if v := recover(); v != nil {
		logger.ErrorContext(ctx, "worker panic", mlog.Recovered(v))
		// ... panic.value=boom panic.type=string panic.stack="goroutine 1 [running]:\n..."
	}
}()
```

Call `Recovered` inside the deferred function that calls recover, while the call stack still contains the place where the panic happened.

## Drivers

| Driver | Option | Default value | Description |
| --- | --- | --- | --- |
| `console` | `stream` | `stdout` | `stdout` or `stderr` |
| `file` | `path` | required | Path of the log file; the directory is created if it doesn't exist |
| `file` | `max_size` | `100` | Maximum size of a single file in MB; rotated beyond it |
| `file` | `max_backups` | `10` | Number of old files to keep |
| `file` | `max_age` | `30` | Days to keep old files |
| `file` | `compress` | `true` | Whether to compress old files with gzip |

- Option values may also be written as strings (after `${VAR}` is expanded in the config, everything is a string), and are converted to numbers and booleans automatically.
- Unrecognized options are an error, for example writing `stream` as `steam`: `mlog: outputs[0] (console): decode options: ... has invalid keys: steam`.

### file

- Files are written with [lumberjack](https://github.com/natefinch/lumberjack), rotated by size only, not by date; old file names carry the time of rotation.
- The file is only opened on the first log write: problems such as missing write permission don't make `New` fail, but fail when writing logs, and are handled as described in [Output failure](#output-failure).
- A file can be written by only one process; multiple processes (including several instances on the same machine) must be configured with different `path`s.

## Output failures and nesting

### Output failure

When one output fails to write (disk full, no permission, and so on), the other outputs still write, and the record is written to standard output in text format together with the failure reason (the `log_error` field), so it is never silently lost:

```text
time=... level=ERROR msg="load order failed" channel=order id=42 log_error="outputs[1] (file): write runtime/logs/app.log: no space left on device"
```

If writing to standard output fails too, it gives up.

### Nesting

When an output logs while handling a log record (for example a driver that writes to a database calls code that logs), the calls nest level by level. Beyond 5 levels the record is no longer given to the outputs and is only written to standard output, with `log_error` set to `mlog: max call depth exceeded` (`ErrCallDepth`).

The nesting depth is kept in the ctx passed to the outputs. When a driver doesn't pass ctx down (it uses `context.Background()` or a method without ctx), it instead counts the `Handle` calls in the current goroutine's call stack that haven't returned yet, which stops nesting just the same. The call stack only needs counting while another log record is being handled, so there is no extra cost when no logging is concurrent.

## Writing a driver

A driver is a `Factory`: it creates a `slog.Handler` from one output's configuration, and returns an `io.Closer` when resources need to be released. Register it with `Register` in the driver package's `init()`; once the application blank-imports the driver package, `driver: <name>` can be used in the configuration:

```go
type Factory func(cfg OutputConfig, opts *slog.HandlerOptions) (h slog.Handler, closer io.Closer, err error)
```

```go
package mydriver

import (
	"io"
	"log/slog"

	"github.com/go-viper/mapstructure/v2"

	"github.com/qq1060656096/drugox/mlog"
)

type options struct {
	Addr string `mapstructure:"addr"`
}

func init() {
	mlog.Register("mydriver", func(cfg mlog.OutputConfig, opts *slog.HandlerOptions) (slog.Handler, io.Closer, error) {
		var o options
		if err := mapstructure.Decode(cfg.Options, &o); err != nil { // the driver's own options
			return nil, nil, err
		}
		w, err := dial(o.Addr)
		if err != nil {
			return nil, nil, err
		}
		if cfg.Format == "json" {
			return slog.NewJSONHandler(w, opts), w, nil
		}
		return slog.NewTextHandler(w, opts), w, nil
	})
}
```

- `opts` already has this output's level and `AddSource` set; pass it through unchanged when creating slog's handler.
- `cfg.Options` holds the driver's own options. The built-in drivers decode with `ErrorUnused` (unrecognized options are an error) and `WeaklyTypedInput` (strings are converted automatically); drivers you write should do the same.
- When a handler fails to write, return the error from `Handle`, so that `Logger` writes the record to standard output.
- When you wrap a handler yourself, `WithAttrs` and `WithGroup` must also return the wrapped handler. If you only embed `slog.Handler`, those two methods return the embedded handler, and loggers returned by `Channel` bypass your wrapper.
- `Logger.Close` closes the `io.Closer`s returned by drivers in the reverse order of creation; return nil when nothing needs closing.
- Errors returned by a `Factory` don't need to include the package name or output position; `New` adds them uniformly, such as `mlog: outputs[1] (mydriver): ...`.
- `Register` panics on a duplicate name or a nil `Factory`, like `database/sql.Register`. `Drivers()` returns the registered driver names.

### Writing by level

When the target writes differently by level (such as syslog), you can't just give slog an `io.Writer`; choose the way to write by `r.Level` inside the handler. `Severity` converts a level into an RFC 5424 severity:

| Level | `Severity` | syslog |
| --- | --- | --- |
| `error` and above | 3 | `LOG_ERR` |
| `warn` | 4 | `LOG_WARNING` |
| `info` | 6 | `LOG_INFO` |
| `debug` | 7 | `LOG_DEBUG` |

A value between two levels counts as the lower one, so `info+2` is 6. For a complete syslog driver, see `Example_syslogDriver` in [example_syslog_test.go](example_syslog_test.go): each record is written to syslog at its own level, like Drupal's syslog module.

## Relationship to Drupal

| Drupal | mlog |
| --- | --- |
| `\Drupal::logger('mymodule')` | `Logger.Channel("mymodule")` |
| The `$priority` of `LoggerChannelFactory::addLogger()` | The output's `priority` |
| Logger services such as dblog and syslog | Drivers (console and file built in, extended with `Register`) |
| `Error::logException()` | `Err(err)`, `Recovered(v)` |
| `LoggerChannel::MAX_CALL_DEPTH` | Likewise at most 5 levels of nesting; beyond that `ErrCallDepth` is returned |
| uid, ip, request_uri and referer attached to every log record | Request fields put into ctx by HTTP middleware with `WithAttrs`; see [Request fields](#request-fields) |
| Placeholders in messages (`@name`, `%name`) | Structured fields: `logger.Info("order created", "id", 42)` |

As in Drupal, every output receives the logs of all channels; outputs run in descending `priority`, and ties follow the configuration order.

What is not done:

| Not done | Reason and alternative |
| --- | --- |
| notice, critical, alert and emergency of `RfcLogLevel` | Only the 4 slog levels are used; see [Levels](#levels). When writing to syslog, convert with `Severity` |
| dblog (writing logs to a database) | Not built in; write a driver with `Register` when needed, see [Writing a driver](#writing-a-driver) |

## Error handling

| Error | Scenario |
| --- | --- |
| `ErrNoOutputs` | The configuration has no outputs |
| `ErrUnknownDriver` | The output's driver is not registered, or `driver` is not set |
| `ErrInvalidLevel` | A level is misspelled, such as `verbose` or `notice` |
| `ErrInvalidFormat` | `format` is neither `text` nor `json` |
| `ErrCallDepth` | Logging nested more than 5 levels |

The first four are returned by `Validate` and `New`, may be wrapped, and are checked with `errors.Is`:

```go
l, err := mlog.New(cfg)
if errors.Is(err, mlog.ErrUnknownDriver) {
	// forgot to blank-import the driver package, or driver is misspelled
}
```

`ErrCallDepth` is returned by the root handler's `Handle`; when logging through a `*slog.Logger`, slog ignores this error, and it can only be seen in the `log_error` field of the record written to standard output. Other errors returned by this package all start with `mlog:`.

## API overview

| Name | Description |
| --- | --- |
| `New(cfg) (*Logger, error)` | Validates the config and creates each output in order |
| `(Config).Validate() error` | Validates the config, returning all errors at once |
| `(*Logger).Channel(name) *slog.Logger` | Returns a logger with `channel=name`; the same channel name reuses the same instance |
| `(*Logger).Slog() *slog.Logger` | The root logger without `channel` |
| `(*Logger).Handler() slog.Handler` | The root handler: adds the fields in ctx and dispatches to all outputs by `priority` |
| `(*Logger).Close() error` | Closes the outputs in the reverse order of creation; safe to call multiple times |
| `WithAttrs(ctx, attrs...) context.Context` | Returns a new ctx carrying the fields; calling it several times appends |
| `AttrsFromContext(ctx) []slog.Attr` | Returns the fields in ctx (a copy) |
| `Err(err) slog.Attr` | The `error` field for logging errors |
| `Recovered(v) slog.Attr` | The `panic` field for logging panics |
| `Severity(level) int` | The RFC 5424 severity for a level |
| `Register(name, f)` | Registers a driver; call it in the driver package's `init()` |
| `Drivers() []string` | The registered driver names, sorted |
| `Factory` | For writing drivers; see [Writing a driver](#writing-a-driver) |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/mlog
```

## Tests

```bash
go test ./mlog/...
```

`Example` in `example_test.go` has `// Output:` and runs as a test, so the output stays consistent with the documentation; `ExampleNew` and `Example_syslogDriver` create log files and connect to syslog, so they are only compiled, not run.

Business code depends only on `*slog.Logger`, so unit tests don't need `mlog`:

```go
var buf bytes.Buffer
logger := slog.New(slog.NewTextHandler(&buf, nil)) // write to buf when you need to check log content
svc := NewOrderService(logger)

svc = NewOrderService(slog.New(slog.DiscardHandler)) // discard when you don't care about logs
```
