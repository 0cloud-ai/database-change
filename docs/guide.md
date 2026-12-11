# dbchange user guide

[简体中文](guide.zh-CN.md) · [Home](../README.md) · [Architecture](design.en.md)

## Installation

Use Go 1.23 or later to build or install the CLI.

~~~sh
go install github.com/0cloud-ai/database-change/cmd/dbchange@main
dbchange version
~~~

You can also download the archive for your OS and architecture. Download `SHA256SUMS` to the same directory as the archive. On Linux, verify the downloaded file before extracting it. [GitHub Release v0.0.1](https://github.com/0cloud-ai/database-change/releases/tag/v0.0.1)

~~~sh
archive=dbchange-v0.0.1-linux-amd64.tar.gz
grep -F "  $archive" SHA256SUMS | sha256sum -c -
tar -xzf "$archive"
./dbchange version
~~~

On macOS, use `shasum -a 256 -c -` in place of `sha256sum -c -`. On Windows, use `Get-FileHash -Algorithm SHA256` and compare the result with the corresponding entry in `SHA256SUMS`. Extract the ZIP and put `dbchange.exe` on your `PATH`.

## Migration files

A **migration group** is one directory. Its name is the group ID and must be unique within the target database. Keep each table's full definition under `ddl/` and each version's paired scripts under `changes/`. The same numeric version may appear in different groups.

~~~text
migrations/
  billing/
    group.json
    changes/
      0001_create_invoices.up.sql
      0001_create_invoices.down.sql
    ddl/
      invoices.sql
  accounts/
    changes/
      0001_create_accounts.up.sql
      0001_create_accounts.down.sql
    ddl/
      public.accounts.sql
~~~

- File names use `<version>_<name>.up.sql` and `<version>_<name>.down.sql`. Versions are positive integers ordered numerically, with gaps allowed. `1` and `0001` are the same version.
- Each `ddl/` file defines one table and can include its constraints and indexes. Name it `<table>.sql` or `<schema>.<table>.sql`. PostgreSQL defaults to `public`, SQLite uses `main`, and MySQL uses the database selected by the connection.
- For a structural change, update the full table definition and add both direction scripts. Use a new version for corrections to applied migrations. History checks the original bytes of both scripts.

`group.json` is optional. Set `dialect` to `postgres`, `mysql`, or `sqlite`. The default is `postgres`. With `disableDml` set to `true`, both directions and archived rollbacks only accept supported DDL.

~~~json
{
  "dialect": "mysql",
  "disableDml": true
}
~~~

The first release covers common table, column, constraint, and index operations. Reversible data changes use a literal single-row insert paired with a delete that matches the full row. [Offline validation](design.en.md#offline-validation)

## Command reference

Specify `--dir` before the command. A directory containing `changes/` or `ddl/` selects one group. A root directory selects its immediate group directories. A directory that contains both its own migrations and child groups is ambiguous and is rejected.

~~~sh
dbchange --dir ./migrations/billing validate
dbchange --dir ./migrations validate
~~~

| Command | Database access | Root folder | Result |
| --- | --- | --- | --- |
| `exec migrate [--to N]` | Read/write | Without `--to` | Reaches the target, defaulting to the latest local version |
| `exec up [--steps N]` | Read/write | Yes | Applies pending versions |
| `exec down (--steps N \| --to N)` | Read/write | No | Rolls back by step count or to a target |
| `exec repair` | Read/write | No | Reconciles interrupted MySQL DDL |
| `exec adopt --version N` | Read/write | No | Registers a verified baseline |
| `plan migrate/up/down/repair/adopt` | Read-only | Same as `exec` | Accepts the same arguments and previews all operations |
| `status [--table NAME]` | Read-only | Yes | Reports group checkpoints or the group owning a table |
| `init --table NAME [--table NAME ...] [--dialect D]` | Read-only | No | Inspects tables and generates local baseline files |
| `create [--version N] NAME` | Offline | No | Creates paired SQL templates |
| `validate` | Offline | Yes | Validates upgrades, target DDL, and rollbacks |
| `schema` | Offline | Yes | Reports the target schema in `ddl/` |

Every command accepts `--json` to select the output format.

`dbchange version` and `dbchange help` work without a path. Exit status `0` means success, `2` means invalid arguments, and `1` covers validation or execution failures. When a command accepts a root and `--steps N`, the limit applies to each group.

## Deployment

Set `DATABASE_URL` for online commands. Use the connection for the selected group and dialect.

| Dialect | Example `DATABASE_URL` |
| --- | --- |
| PostgreSQL | `postgres://user:password@db.example:5432/app?sslmode=require` |
| MySQL | `mysql://user:password@db.example:3306/app?tls=true` or a Go MySQL driver DSN |
| SQLite | `./billing.sqlite` or `sqlite:///srv/app/billing.sqlite` |

MySQL migrations use InnoDB and require foreign-key checks and strict SQL mode. Separate MySQL DDL and DML into different versions. On Windows PowerShell, set environment variables with `$env:DATABASE_URL = "…"`.

A root-level online command uses one database. When groups go to different databases, run one command per group.

~~~sh
DATABASE_URL="$ACCOUNTS_DATABASE_URL" dbchange --dir ./migrations/accounts exec up
DATABASE_URL="$BILLING_DATABASE_URL" dbchange --dir ./migrations/billing exec up
~~~

For a shared database, a root-level `exec up` checks all selected groups before applying changes in group ID order. If a database operation fails after some groups have completed, those groups retain their committed checkpoints. Use `status` to see where to resume.

### Deploy to a target version

Build `exec migrate` from the source on `main` with `go install ./cmd/dbchange`. Use the same deployment command with the migration files packaged in the new or previous application image.

~~~sh
dbchange --dir ./migrations/billing exec migrate
~~~

The target defaults to the latest local version. With a single group, pass `--to N` to select a specific local version. A higher target applies upgrades, a lower target rolls back, and an equal target executes no migration SQL. When an older image lacks the newer scripts, online rollback reads them from the database's migration archive. History checks and the adoption baseline still apply. An empty migration directory can roll an applied group back to zero only with an explicit `--to 0`.

~~~sh
dbchange plan migrate --dir ./migrations/billing --to 2 --json
dbchange status --dir ./migrations --table public.invoices --json
~~~

At the migration root, each group targets its latest local version. Execution checks all groups, then acquires each group's lock and plans again before applying it.

### Docker CI

Install `dbchange` in the build stage and copy in the migration directories. The build fails if the validation command fails.

~~~dockerfile
COPY migrations/ /app/migrations/
RUN dbchange --dir /app/migrations validate
~~~

Validation needs only the files in the image. Run the separate online `exec up` command during deployment with the target `DATABASE_URL`.

### Export JSON for a CD engine

`plan` uses `DATABASE_URL` to build the execution plan in a read-only transaction. For SQLite, the database file must already exist and may be empty.

~~~sh
dbchange plan migrate --dir ./migrations/billing --json > plan.json
dbchange plan down --dir ./migrations/billing --to 1 --json > rollback.json
~~~

The plan carries `format_version`, the dialect, `bootstrap` batches, and each group's start and target versions, `history_before`, and ordered `batches`. Each batch declares whether it is `transactional`. SQLite uses a single transaction for group changes, PostgreSQL commits by migration version, and MySQL DDL runs between the transactions that start its journal and record success.

The ordered `operations` include application SQL, metadata writes, and ownership checks. An upgrade inserts both scripts and their hashes into `migration_history`. A rollback deletes each reverted version's row. Bind `args` as parameters and replace `{"runtime":"utc_rfc3339"}` with the execution time in UTC RFC 3339 format. The executor must honor `check_owner`, `expected_affected_rows`, the DML `seed_guard`, and the SQLite `drop_guard`.

A plan describes the database at the time of the read. An external executor needs to acquire the dialect's locks, recheck the history and checkpoint, and preserve the transaction and recovery boundaries of the batches. Planning failures return a nonzero exit status and no plan on standard output.

## Existing databases

`init` reads only the tables listed by repeated `--table` arguments. It generates complete table definitions and paired `0001_baseline` scripts in a new group. Review and validate the files before recording the baseline. Point `DATABASE_URL` at the existing database for `init` and `exec adopt`.

~~~sh
dbchange --dir ./migrations/billing init --dialect postgres \
  --table public.invoices \
  --table public.invoice_items

dbchange --dir ./migrations/billing validate
dbchange --dir ./migrations/billing exec adopt --version 1
dbchange --dir ./migrations/billing status
~~~

`exec adopt` checks the live schema and table ownership before recording version 1. It writes migration metadata while preserving existing rows. The adopted baseline is the lowest valid rollback target. On an empty database, use `exec up` to create the tables from the baseline script.

## Rollback

With the current migration source, preview and revert the most recent version by step count.

~~~sh
dbchange --dir ./migrations/billing plan down --steps 1
dbchange --dir ./migrations/billing exec down --steps 1
~~~

To restore an older application image, run `exec down --to` with that image's migration source and target checkpoint. For example, the database is at version 3 and the older image expects version 2.

~~~sh
dbchange --dir ./migrations/billing exec down --to 2
~~~

The tool checks the local history prefix, verifies the archived SQL, and reverts newer versions in descending order. `--to 0` targets an empty group and is available for groups without an adoption baseline. Rollback restores the schema and data effects expressed by the scripts. Dropping a table or column may discard its records.

### Interrupted MySQL DDL

A failed or interrupted MySQL DDL migration leaves a journal entry. Use the same release's migration files to inspect and repair it.

~~~sh
dbchange --dir ./migrations/billing status
dbchange --dir ./migrations/billing exec repair
dbchange --dir ./migrations/billing plan up
~~~

`exec repair` updates metadata if the live schema exactly matches the state before or after the interrupted migration. If it reports an intermediate state, bring the database to one of these known states before retrying. Check the next plan before continuing.

## Go integration

Use an `io/fs.FS` for the same group files used by the CLI. This example embeds the quick start's SQLite group. Copy `examples/sqlite/migrations/` to a directory named `migrations/` next to the Go source. [Quick start](../README.md#quick-start)

~~~go
package billing

import (
    "context"
    "embed"

    dbchange "github.com/0cloud-ai/database-change"
)

//go:embed migrations
var files embed.FS

const groupDir = "migrations/billing"

func Validate(ctx context.Context) error {
    runner, err := dbchange.New(files, nil, dbchange.Options{Dir: groupDir})
    if err != nil {
        return err
    }
    return runner.Validate(ctx)
}

func Migrate(ctx context.Context, dsn string) error {
    pool, err := dbchange.Open(dbchange.SQLite, dsn)
    if err != nil {
        return err
    }
    defer pool.Close()

    runner, err := dbchange.New(files, pool, dbchange.Options{Dir: groupDir})
    if err != nil {
        return err
    }
    return runner.Up(ctx, 0)
}
~~~

The application owns the returned `*sql.DB` and can also pass an existing pool for the group dialect. A nil pool can call `Validate` and `Schema`. With a pool, use `Status`, `Plan`, `Up`, `Down`, `DownTo`, or `Adopt`. `Up(ctx, 0)` applies all pending versions. [Go package reference](https://pkg.go.dev/github.com/0cloud-ai/database-change@v0.0.1)
