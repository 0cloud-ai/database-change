# database-change

[简体中文](README.zh-CN.md) · [Releases](https://github.com/0cloud-ai/database-change/releases)

**SQL migrations by table group for PostgreSQL, MySQL, and SQLite.** Keep the full desired table definition in `ddl/` and put each version's upgrade and rollback in `changes/`.

## Write a migration

Suppose version `0001` already created `invoices(id)`. To add a `status` column in version `0002`, commit these three files in the `billing` group.

**`ddl/invoices.sql`** shows the complete desired table after this change.

~~~sql
CREATE TABLE invoices (
    id integer PRIMARY KEY,
    status text NOT NULL DEFAULT 'pending'
);
~~~

**`changes/0002_add_status.up.sql`** adds the column to an existing database.

~~~sql
ALTER TABLE invoices ADD COLUMN status text NOT NULL DEFAULT 'pending';
~~~

**`changes/0002_add_status.down.sql`** restores the previous schema by removing the column.

~~~sql
ALTER TABLE invoices DROP COLUMN status;
~~~

Keep the original `0001` scripts. They still describe the first version. The group directory now looks like this. [Browse the complete SQLite example](examples/sqlite/migrations/billing)

~~~text
migrations/billing/
├── group.json
├── ddl/
│   └── invoices.sql
└── changes/
    ├── 0001_create_invoices.up.sql
    ├── 0001_create_invoices.down.sql
    ├── 0002_add_status.up.sql
    └── 0002_add_status.down.sql
~~~

`validate` replays the `up.sql` files in version order, compares the result with `ddl/`, and checks that each `down.sql` restores its previous schema. It runs without database credentials. For example, if the upgrade sets the default to `'pending'` and `ddl/invoices.sql` says `'draft'`, validation reports the difference.

~~~text
changes and ddl disagree: table main.invoices column status differs at position 2
~~~

At deployment, `up` executes the pending upgrade scripts. `down` runs the corresponding rollback scripts in reverse order. The `ddl/` files describe the expected final schema for validation and review.

## Install

Use Go 1.23 or later. Prebuilt archives with SHA-256 checksums are available for Linux, macOS, and Windows on AMD64 and ARM64. [Release downloads](https://github.com/0cloud-ai/database-change/releases/tag/v0.0.1) · [Archive verification](docs/guide.md#installation)

~~~sh
go install github.com/0cloud-ai/database-change/cmd/dbchange@v0.0.1
dbchange version
~~~

## Quick start

Run the checked-in example in a fresh checkout. Its `group.json` selects SQLite and enables DDL-only validation.

~~~sh
git clone https://github.com/0cloud-ai/database-change.git
cd database-change

group=./examples/sqlite/migrations/billing
dbchange --dir "$group" validate
export DATABASE_URL=./billing-demo.sqlite

dbchange --dir "$group" up --steps 1
dbchange --dir "$group" up
dbchange --dir "$group" status
dbchange --dir "$group" down --steps 1
dbchange --dir "$group" status
~~~

The first `up` applies version `1` and creates `invoices`. The second applies version `2`, so `status` reports checkpoint `2`. The rollback removes `status`, keeps the original table, and returns the group to checkpoint `1`.

## Deployment and integration

- Use `migrate` to deploy or roll back with the same command. It selects the direction from the database checkpoint and the migration files in the image. [Deploy to a target version](docs/guide.md#deploy-to-a-target-version)
- Run `validate` during a Docker build, then run `up` against the deployment database. Each group keeps its own checkpoint, even when groups share a database. [Deployment and Docker CI](docs/guide.md#deployment)
- If your CD engine runs migrations, use `up --from 1 --emit-json` to export the pending SQL from checkpoint 1 without connecting to the database. [Export JSON for a CD engine](docs/guide.md#export-json-for-a-cd-engine)
- Run the same migration files from the CLI or embed them in an application with `embed.FS`. [Go integration](docs/guide.md#go-integration)
- Adopt existing tables as a baseline. Roll back to an older application release using SQL archived in the migration history. [Adoption](docs/guide.md#existing-databases) · [Rollback](docs/guide.md#rollback)

## Architecture

![The CLI and Go API share a runner for offline schema validation and online database execution](docs/images/architecture.svg)

The CLI and Go API share the source loader, schema model, and migration runner. PostgreSQL, MySQL, and SQLite provide engine-specific locking and transaction behavior. [Architecture and design](docs/design.en.md) · [CLI reference](docs/guide.md#command-reference)

## Development

~~~sh
go build ./cmd/dbchange
go test ./...
go test -v ./test/scenarios/...
~~~

Set `DBCHANGE_POSTGRES_TEST_URL` and `DBCHANGE_MYSQL_TEST_URL` to disposable test databases to include their online scenarios. Pushing a version tag runs the release workflow. Build the archives locally with `bash scripts/build-release.sh v0.0.1`. [Scenario tests](test/scenarios/README.md) · [Release workflow](.github/workflows/release.yml) · [License](LICENSE)
