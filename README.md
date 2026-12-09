# database-change

[简体中文](README.zh-CN.md) · [Releases](https://github.com/0cloud-ai/database-change/releases)

**SQL migrations by table group for PostgreSQL, MySQL, and SQLite.**

Use the `dbchange` CLI in a deploy job or run the same migrations from Go. Give each application its own migration group, even when several applications share a database. Keep a complete definition of each table beside its versioned changes so that code review shows both the change and the resulting schema.

![Architecture showing the CLI and Go API feeding a shared runner, with offline validation and online database execution](docs/images/architecture.svg)

## What you can do

- **Validate before deploying.** Apply the changes to an in-memory schema, compare it with `ddl/`, and check the inverse scripts. Run this in CI without a database.
- **Deploy groups independently.** Each group has its own checkpoint and table ownership. Groups can share a database or use separate databases.
- **Start from an existing schema.** Export selected tables and adopt a verified baseline before applying new migrations.
- **Roll back with an older application image.** Select a target version and replay the original rollback scripts from database history.

## Install

Prebuilt archives cover Linux, macOS, and Windows on AMD64 and ARM64. Go installation requires Go 1.23 or later and builds without CGO. [Release downloads](https://github.com/0cloud-ai/database-change/releases/tag/v0.0.1) · [Archive verification](docs/guide.md#installation)

~~~sh
go install github.com/0cloud-ai/database-change/cmd/dbchange@v0.0.1
dbchange version
~~~

## Quick start

Run this in an empty working directory to create a SQLite migration group, validate it offline, apply it, and roll it back.

~~~sh
mkdir -p migrations/billing/changes migrations/billing/ddl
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

`status` reports checkpoint `1` after the upgrade. The rollback drops the example table. Each subsequent schema change needs matching `.up.sql`, `.down.sql`, and updated table definitions.

## Documentation

| Topic | What it covers |
| --- | --- |
| [CLI and migration files](docs/guide.md#command-reference) | Commands, `--dir`, and the layout of a group |
| [Deployment and Docker CI](docs/guide.md#deployment) | Database URLs, offline builds, and groups on different databases |
| [Adoption and rollback](docs/guide.md#existing-databases) | Existing schemas, earlier releases, and MySQL recovery |
| [Go integration](docs/guide.md#go-integration) | `embed.FS`, offline validation, and migration execution |
| [Architecture and design](docs/design.en.md) | Schema model, metadata, locking, and transaction boundaries |

## Development

~~~sh
go build ./cmd/dbchange
go test ./...
go test -v ./test/scenarios/...
~~~

Use disposable PostgreSQL and MySQL test databases via `DBCHANGE_POSTGRES_TEST_URL` and `DBCHANGE_MYSQL_TEST_URL` to include their online scenarios. Pushing a version tag runs the release workflow and publishes verified archives. [Scenario tests](test/scenarios/README.md) · [Release workflow](.github/workflows/release.yml) · [License](LICENSE)

Build release archives locally with `bash scripts/build-release.sh v0.0.1`. To retry an existing tag, dispatch the Release workflow manually.
