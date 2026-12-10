# dbchange user guide

[简体中文](guide.zh-CN.md) · [Home](../README.md) · [Architecture](design.en.md)

## Installation

Use Go 1.23 or later to build or install the CLI.

~~~sh
go install github.com/0cloud-ai/database-change/cmd/dbchange@v0.0.1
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

| Command after `dbchange --dir PATH` | Database access | Root folder | Result |
| --- | --- | --- | --- |
| `create [--version N] NAME` | Offline | Single group | Creates paired templates under `changes/` |
| `validate` | Offline | Supported | Checks forward replay, latest DDL, and each rollback |
| `schema [--json]` | Offline | Supported | Shows the desired schema from `ddl/` |
| `status [--json]` | Read-only | Supported | Reports checkpoints, pending versions, and history mismatches |
| `plan up [--steps N] [--json]` | Read-only | Supported | Previews upgrades |
| `plan down --steps N [--json]` | Read-only | Supported | Previews rollback by step count |
| `init --table NAME [--table NAME ...] [--dialect D]` | Read-only | Single group | Exports table definitions and baseline scripts |
| `adopt --version N` | Metadata writes | Single group | Registers a verified baseline |
| `migrate [--to N]` | Read/write | Supported without `--to` | Automatically upgrades or rolls back to the target |
| `migrate [--to N] --emit-json [--from N]` | Read-only, offline with `--from` | Supported when online without `--to` | Exports the SQL needed to reach the target |
| `up [--steps N]` | Read/write | Supported | Applies pending changes |
| `down --steps N` or `down --to N` | Read/write | Single group | Reverts recent versions or rolls back to an archived target |
| `up [--steps N] --emit-json [--from N]` | Read-only, offline with `--from` | Supported when online | Exports ordered upgrade SQL |
| `down (--steps N \| --to N) --emit-json [--from N]` | Read-only, offline with `--from` | Single group | Exports ordered rollback SQL |
| `repair` | Metadata writes | Single group | Reconciles an interrupted MySQL DDL operation |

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
DATABASE_URL="$ACCOUNTS_DATABASE_URL" dbchange --dir ./migrations/accounts up
DATABASE_URL="$BILLING_DATABASE_URL" dbchange --dir ./migrations/billing up
~~~

For a shared database, a root-level `up` checks all selected groups before applying changes in group ID order. If a database operation fails after some groups have completed, those groups retain their committed checkpoints. Use `status` to see where to resume.

### Deploy to a target version

Build `migrate` from the source on `main` with `go install ./cmd/dbchange`. Use the same deployment command with the migration files packaged in the new or previous application image.

~~~sh
dbchange --dir ./migrations/billing migrate
~~~

The target defaults to the latest local version. With a single group, pass `--to N` to select a specific local version. A higher target applies upgrades, a lower target rolls back, and an equal target executes no migration SQL. When an older image lacks the newer scripts, online rollback reads them from the database's migration archive. History checks and the adoption baseline still apply. An empty migration directory can roll an applied group back to zero only with an explicit `--to 0`.

~~~sh
dbchange --dir ./migrations/billing migrate --to 2 --emit-json
dbchange --dir ./migrations/billing migrate --from 1 --emit-json > plan.json
~~~

The exported plan's `direction` is `up`, `down`, or `none`. With `--from`, the command uses the supplied checkpoint offline and requires local files through that version. An online root-level run uses each group's latest local version. JSON export returns an array of plans. Direct execution checks all plans before running each group in order.

### Docker CI

Install `dbchange` in the build stage and copy in the migration directories. The build fails if the validation command fails.

~~~dockerfile
COPY migrations/ /app/migrations/
RUN dbchange --dir /app/migrations validate
~~~

Validation needs only the files in the image. Run the separate online `up` command during deployment with the target `DATABASE_URL`.

### Export JSON for a CD engine

Use `--emit-json` when your deployment engine executes the SQL and manages its own migration history. Pass the engine's current checkpoint with `--from` for a single group. This mode validates the migration files and ignores `DATABASE_URL`. Use `--from 0` for a group with no applied changes.

~~~sh
dbchange --dir ./examples/sqlite/migrations/billing up --from 1 --emit-json > plan.json
dbchange --dir ./examples/sqlite/migrations/billing down --from 2 --to 1 --emit-json > rollback.json
~~~

The upgrade command prints the following plan.

~~~json
{
  "format_version": 1,
  "group": "billing",
  "dialect": "sqlite",
  "direction": "up",
  "from_version": 1,
  "to_version": 2,
  "migrations": [
    {
      "version": 2,
      "name": "add_status",
      "file": "billing/changes/0002_add_status.up.sql",
      "sha256": "c4d485f9d38457c69a5b9ee3539e42430a9dad4c4d046b092acf126723c362e5",
      "sql": "ALTER TABLE invoices ADD COLUMN status text NOT NULL DEFAULT 'pending';\n",
      "statements": [
        {"sql": "ALTER TABLE invoices ADD COLUMN status text NOT NULL DEFAULT 'pending'"}
      ]
    }
  ]
}
~~~

Each migration's `sql` preserves the original UTF-8 script, and `sha256` covers its bytes. Use either the complete script or the ordered `statements` according to your executor's interface. Reversible data statements include `expected_affected_rows` set to `1`. Migrations are sorted in execution order, ascending for `up` and descending for `down`. A no-op yields `"migrations": []` with equal start and target versions. Planning errors return a nonzero exit status and no JSON.

Without `--from`, the command reads the group's checkpoint from dbchange history via `DATABASE_URL`. An online root-level `up --emit-json` returns an array of group plans. Online `down --to` can get newer rollback scripts from dbchange's archive. Offline rollback requires local migration files through the supplied checkpoint. Keep that migration bundle available if your CD engine plans rollbacks from its own history.

Export runs no migration SQL and writes no dbchange history. The CD engine must recheck `from_version` before execution, handle concurrency, live database checks, transaction and recovery behavior, and advance its own checkpoint after success.

## Existing databases

`init` reads only the tables listed by repeated `--table` arguments. It generates complete table definitions and paired `0001_baseline` scripts in a new group. Review and validate the files before recording the baseline. Point `DATABASE_URL` at the existing database for `init` and `adopt`.

~~~sh
dbchange --dir ./migrations/billing init --dialect postgres \
  --table public.invoices \
  --table public.invoice_items

dbchange --dir ./migrations/billing validate
dbchange --dir ./migrations/billing adopt --version 1
dbchange --dir ./migrations/billing status
~~~

`adopt` checks the live schema and table ownership before recording version 1. It writes migration metadata while preserving existing rows. The adopted baseline is the lowest valid rollback target. On an empty database, use `up` to create the tables from the baseline script.

## Rollback

With the current migration source, preview and revert the most recent version by step count.

~~~sh
dbchange --dir ./migrations/billing plan down --steps 1
dbchange --dir ./migrations/billing down --steps 1
~~~

To restore an older application image, run `down --to` with that image's migration source and target checkpoint. For example, the database is at version 3 and the older image expects version 2.

~~~sh
dbchange --dir ./migrations/billing down --to 2
~~~

The tool checks the local history prefix, verifies the archived SQL, and reverts newer versions in descending order. `--to 0` targets an empty group and is available for groups without an adoption baseline. Rollback restores the schema and data effects expressed by the scripts. Dropping a table or column may discard its records.

### Interrupted MySQL DDL

A failed or interrupted MySQL DDL migration leaves a journal entry. Use the same release's migration files to inspect and repair it.

~~~sh
dbchange --dir ./migrations/billing status
dbchange --dir ./migrations/billing repair
dbchange --dir ./migrations/billing plan up
~~~

`repair` updates metadata if the live schema exactly matches the state before or after the interrupted migration. If it reports an intermediate state, bring the database to one of these known states before retrying. Check the next plan before continuing.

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
