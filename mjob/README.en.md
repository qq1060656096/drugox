# mjob

[简体中文](README.md) | English

The `mjob` package defines run-to-completion tasks (jobs), the counterpart of Drupal's `hook_cron`: cleaning up expired files, summarizing data once a day, putting pending database records into a queue. Such work is written as a job and run by the system scheduler (crontab, a Kubernetes CronJob) or by hand. This package only runs a job once and logs it; it does no scheduling.

```go
import "github.com/qq1060656096/drugox/mjob"
```

| Name | Purpose | Drupal |
| --- | --- | --- |
| `Job` | A job: name, description, `Run` | A module's `hook_cron()` |
| `Run(ctx, logger, job)` | Runs a job once and logs its start and end | `Cron::run()` invoking one module's `hook_cron` |

Projects started with the `app` package do not call `Run` directly: modules return their jobs from `Module.Jobs`, `job list` on the application's command line lists them, and `job run <module>:<job>` runs one. See [app](../app/README.en.md#job-list-and-job-run).

## Features

- **Scheduling is left to the system**: the run time lives in crontab or a Kubernetes CronJob, so the application needs no resident scheduler and instances do not compete to run a job.
- **Each job runs on its own**: one job, one schedule, and a failure only affects that job; unlike Drupal, where each cron run calls every module's `hook_cron`.
- **Uniform logs**: one log record each for start, end and failure, with the duration; every record the job logs through its ctx carries `job=<job name>`.
- **Failures are visible**: when the job returns an error or panics, `Run` returns an error and `job run` exits with a non-zero code, so the scheduler can alert.

## Quick start

Return the jobs from a module. `a` is not initialized yet when the jobs are built, so use it only inside `Run`:

```go
func Module() app.Module {
	return app.Module{
		Name: "article",
		Jobs: func(a *app.App) []mjob.Job {
			return []mjob.Job{{
				Name:        "clean_drafts",
				Description: "Delete drafts not updated for 30 days",
				Run: func(ctx context.Context) error {
					return cleanDrafts(ctx, a.DB.MustDefault())
				},
			}}
		},
	}
}
```

List and run:

```bash
./shop job list
./shop job run article:clean_drafts
```

Run it at 3 a.m. every day from crontab:

```text
0 3 * * * cd /srv/shop && ./shop job run article:clean_drafts
```

On Kubernetes use a CronJob with the command `["./shop", "job", "run", "article:clean_drafts"]`.

Without `app`, call `Run` directly:

```go
err := mjob.Run(ctx, logger, job) // a nil logger means slog.Default()
```

## Job names

A job name starts with a lowercase letter and contains only lowercase letters, digits and underscores, without the module name, as in `clean_drafts`. In `app` a job name only has to be unique within its module, and the full job name is `<module>:<job>`, as in `article:clean_drafts`: module names are already unique, so full job names are too, and a crontab line shows which module the job belongs to. After `drugox module new` copies a module, the full job names switch to the new module name without code changes.

`Job.Validate` checks the name and `Run`; `app` checks the jobs of all modules when it builds the command line and panics on an invalid name or a name repeated within a module.

## Logs

`Run` logs three messages, each with `duration`:

| Message | Level | When |
| --- | --- | --- |
| `job started` | info | The job starts |
| `job finished` | info | `Run` returns nil |
| `job failed` | error | `Run` returns an error or panics, with `error`; on a panic also `panic` (value, type, stack) |

The ctx the job receives carries `job=<job name>` through `mlog.WithAttrs`, so records the job logs with `logger.InfoContext(ctx, ...)` carry it too. `job run` in `app` uses the `job` log channel and passes the full job name to `Run`, so the logs show `job=article:clean_drafts` and errors read `mjob: job article:clean_drafts: ...`.

## What it does not do

| Concern | Who handles it |
| --- | --- |
| Scheduling | The system scheduler (crontab, a Kubernetes CronJob) |
| Locking | A job that must not run in parallel locks in `Run` itself, for example with Redis `SET NX` or a database lock; a Kubernetes CronJob can set `concurrencyPolicy: Forbid` |
| Retries | `Run` retries itself, or waits for the next run |
| Timeouts | `Run` uses `context.WithTimeout` itself |
| Arguments | Jobs take no arguments; work that needs them is a module command (`Module.Commands`) |

When a run has a lot of data to process, the job can just put the data into a queue and let the queue's consumers process it item by item.

## Mapping to Drupal

| Drupal | mjob |
| --- | --- |
| `hook_cron()` | `Job.Run` |
| A module implementing `hook_cron` | `Jobs` of `app.Module` |
| crontab calling `/cron/<key>`, `drush cron` | The system scheduler calling `job run <module>:<job>` |
| The `cron` lock of `Cron::run()` | Not done; `Run` locks itself |
| `system.cron_last` | Not done; see the `job finished` log |
| automated_cron (runs after a request ends) | Not done |

Each Drupal cron run calls every module's `hook_cron`, and a task has to decide by itself whether it is due (for example by comparing the last run time); here each job runs on its own, and its run time lives in the system scheduler.

## Errors

| Error | When |
| --- | --- |
| `ErrInvalidJob` | `Validate`: the job name is invalid or `Run` is nil |
| `mjob: job <name>: <original error>` | `Run`: the job returned an error, reachable with `errors.Is` and `errors.As` |
| `mjob: job <name> panicked: <value>` | `Run`: the job panicked, and the panic was recovered |

## API overview

| Name | Description |
| --- | --- |
| `Job` | A job: `Name`, `Description`, `Run func(ctx) error` |
| `(Job) Validate() error` | Checks the job name and `Run`, returning an error wrapping `ErrInvalidJob` if invalid |
| `Run(ctx, logger, job) error` | Runs a job once, logs it, recovers panics |
| `ErrInvalidJob` | The job is invalid |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/mjob
```

## Tests

```bash
go test ./mjob/...
```

`ExampleRun` in `example_test.go` has `// Output:` and runs as a test.

To test a job itself, call `Job.Run` directly instead of going through `mjob.Run`; to check the logs, pass a recording `slog.Logger` to `mjob.Run`.
