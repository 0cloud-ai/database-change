# database-change

Database migrations in Go for PostgreSQL, MySQL, and SQLite. Use the `dbchange` CLI or embed migrations in a Go application.

A **migration group** owns one or more tables and their migration history. Each group keeps paired SQL changes and a complete table definition per file. Offline validation checks both directions of every change and compares the resulting schema with those definitions.

## Install

Use Go 1.23 or later. The CLI builds without CGO.

~~~sh
go install github.com/0cloud-ai/database-change/cmd/dbchange@latest
~~~

Prebuilt archives for Linux, macOS, and Windows are available with SHA-256 checksums. [GitHub Releases](https://github.com/0cloud-ai/database-change/releases)

For a local checkout, use `go build ./cmd/dbchange`.

## Quick start

Use SQLite to try the complete workflow without a server.

~~~sh
mkdir -p migrations/billing/ddl migrations/billing/changes
printf '{"dialect":"sqlite"}\n' > migrations/billing/group.json

cat > migrations/billing/ddl/invoices.sql <<'SQL'
CREATE TABLE invoices (
    id integer PRIMARY KEY,
    status text NOT NULL DEFAULT 'pending'
);
SQL

cp migrations/billing/ddl/invoices.sql migrations/billing/changes/0001_create_invoices.up.sql
printf 'DROP TABLE invoices;\n' > migrations/billing/changes/0001_create_invoices.down.sql

dbchange --dir ./migrations validate
export DATABASE_URL=./billing.sqlite
dbchange --dir ./migrations/billing plan up
dbchange --dir ./migrations/billing up
dbchange --dir ./migrations/billing status
dbchange --dir ./migrations/billing down --steps 1
~~~

With a PostgreSQL group, use a `postgres://` URL and qualify tables outside the default `public` schema. With MySQL, set `"dialect":"mysql"` and use an InnoDB database selected by a `mysql://` URL or a Go MySQL driver DSN. With SQLite, set `"dialect":"sqlite"` and provide a file path or URI. Groups without a dialect setting use PostgreSQL.

Set `disableDml` to `true` when a group should contain only DDL:

~~~json
{
  "dialect": "postgres",
  "disableDml": true
}
~~~

The setting applies to both migration directions and to rollback scripts read from the database archive. It defaults to `false`.

A group directory selects that group. A migration root selects all immediate group directories for `validate`, `schema`, `status`, `plan`, and `up`. Online batch commands use one database. Run each group separately with its own `DATABASE_URL` when databases differ.

## Everyday use

| Command | Database | Purpose |
| --- | --- | --- |
| `create [--version N] <name>` | Offline | Create paired change templates |
| `validate` | Offline | Check SQL, schema consistency, and reversible migrations |
| `schema [--json]` | Offline | Show the latest desired table definitions |
| `status [--json]` | Read-only | Show each group's checkpoint, pending changes, and history conflicts |
| `plan up` / `plan down --steps N` | Read-only | Preview changes against actual history |
| `init --table <name>` | Read-only | Export selected existing tables and a baseline |
| `adopt --version 1` | Metadata writes | Register a matching existing schema as the first version |
| `up [--steps N]` | Read/write | Apply migrations |
| `down --steps N` / `down --to N` | Read/write | Roll back recent migrations or reach a specified version |
| `repair` | Metadata writes | Resolve interrupted MySQL DDL against the before and after schemas |

For an existing database, run `init` with one `--table` per managed table, review the generated files, run `validate`, then `adopt --version 1`. Adoption records a baseline without re-running its SQL. An adopted group can roll back to that baseline.

`down --to N` can use an older release's migration files. It verifies the local prefix and replays the original rollback scripts archived in database history. A release's scripts should be immutable after deployment.

Offline validation supports common table, column, constraint, and index changes. It rejects operations outside the implemented SQL subset. Data migrations support literal single-row inserts paired with an exact guarded delete. PostgreSQL commits each version with its history. SQLite executes the selected group batch in one transaction. MySQL journals DDL before execution because DDL implicitly commits.

## Docker CI

When the builder has `dbchange` installed, run validation before packaging the migration files.

~~~dockerfile
COPY migrations/ /app/migrations/
RUN dbchange --dir /app/migrations validate
~~~

This step works without `DATABASE_URL` or a running database.

## Go library

~~~go
files := os.DirFS(".")
runner, err := dbchange.New(files, pool, dbchange.Options{
    Dir: "migrations/billing",
})
if err != nil {
    return err
}
if err := runner.Validate(ctx); err != nil {
    return err
}
return runner.Up(ctx, 0)
~~~

The `pool` is a `*sql.DB` using the group's driver. Use `dbchange.Open` to open it from a URL or pass an existing pool. The caller owns the pool. Pass `nil` for offline validation and schema inspection. An `embed.FS` works as the source.

## Testing

~~~sh
go test ./...
go test -v ./test/scenarios/...
~~~

Package tests cover SQL parsing, migration files, rollback planning, driver configuration, and the CLI. Each scenario keeps its Go test and assertions beside its own `migrations/` directory. The tests call the public Go API, check expected errors, and verify database state after rejected operations.

SQLite tests use disposable local files. Set `DBCHANGE_POSTGRES_TEST_URL` and `DBCHANGE_MYSQL_TEST_URL` to include server tests. See the suite for individual scenarios and usage. [Scenario tests](test/scenarios/README.md)

## Releases

Pushing a version tag such as `v0.0.1` runs the release workflow. It tests PostgreSQL, MySQL, and SQLite, then packages the CLI for Linux, macOS, and Windows. Each OS has AMD64 and ARM64 archives. GitHub publishes the archives and `SHA256SUMS` after verification.

Use `bash scripts/build-release.sh v0.0.1` to build the same archive set on Linux. An existing tag can be retried using the Release workflow's manual dispatch.

[Design document (中文)](docs/design.md) · [License](LICENSE)
