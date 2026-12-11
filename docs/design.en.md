# dbchange architecture and design

[简体中文](design.md) · [User guide](guide.md) · [Home](../README.md)

dbchange is a Go CLI and library for SQL migrations in PostgreSQL, MySQL, and SQLite. A **migration group** owns one or more tables and their version history. Groups can share a database without sharing a checkpoint, or connect to different databases through their deployment configuration.

![dbchange architecture showing the shared runner, offline validation, online drivers, and migration history in each database](images/architecture.svg)

## Entry points and migration source

The CLI and Go library use the same `Runner`. The CLI selects a group or a root of immediate group directories through `--dir`. The Go library accepts an `fs.FS` and the relative path of a group. That file system may come from the disk or an embedded migration tree.

- The directory name is the group ID. It is unique within the target database. Each qualified table name can belong to one group within that database.
- `changes/` contains a named pair of `.up.sql` and `.down.sql` files per numeric version. Versions sort numerically and can have gaps. Applied versions form a prefix of the ordered source.
- `ddl/` contains one file per table and describes the latest desired schema. A file can also describe the constraints and indexes that belong to that table.
- Optional `group.json` selects the SQL dialect and can enforce DDL-only migrations. The defaults are `postgres` and `disableDml: false`.

dbchange reads historical names from the forward scripts and reserves them for their original group. This lets a rollback restore a dropped or renamed table. [Migration file conventions](guide.md#migration-files)

## Offline validation

`validate` reconciles the versioned changes with the complete table definitions in memory.

1. **Read and parse both inputs.** The dialect-specific parser checks the supported syntax and keeps the original migration bytes for the SHA-256 history checks.
2. **Replay the upgrade history.** Start with an empty model and apply the structural effect of every `up.sql` in numeric order. Resolve tables, columns, indexes, and constraints against the state available at each step.
3. **Compare the target.** Compare the resulting tables, ordered columns, types, defaults, constraints, and indexes with the definitions in `ddl/`. Formatting differences within the supported model are normalized.
4. **Check each inverse.** Apply the paired `down.sql` to the version's post-upgrade model. Its result must match the schema before that version.

For example, if a migration adds `invoices.status` with a default of `'pending'`, the latest `ddl/invoices.sql` has to show the same default. A missing column, a mismatched default, or a rollback that leaves extra schema objects fails validation. Run the same check before a Docker build packages the migration files. [Docker CI](guide.md#docker-ci)

`schema` parses the complete definitions and displays the intended latest structure. Database status is a separate read of the actual checkpoint. A deployment can therefore be behind the latest local DDL while its remaining migration plan is still valid.

### SQL and data changes

The offline model handles common table creation and deletion, column changes and renames, keys, indexes, and simple check constraints. The supported `ALTER TABLE` operations differ by dialect. Statements outside this model, such as dynamic SQL, views, triggers, or expression indexes, fail validation with a source location.

The supported reversible DML inserts one row of explicit literal values. Its inverse deletes the same primary key only when the full row still matches. Static validation pairs the operations by their values. Online execution checks the table's current columns, primary key, and relevant side effects, and requires one affected row. A row edited by the application causes the guarded rollback to fail. Enabling `disableDml` restricts both directions and archived scripts to supported DDL.

## Online planning and execution

`status` and `plan` read metadata in a read-only transaction. `plan` builds the same operations as `exec`, including metadata initialization, history writes, and MySQL journaling. `exec` builds the operations again under its execution lock. A CLI batch preflights all selected groups against one database before it starts executing them in group ID order.

Each target database stores its own metadata. PostgreSQL uses the `dbchange` schema. MySQL and SQLite prefix the tables with `_dbchange_`.

| Metadata | Key | Purpose |
| --- | --- | --- |
| `groups` | Group ID | Tracks the group and its adoption baseline, if set |
| `table_owners` | Schema and table name | Records which group owns each current or historical table |
| `migration_history` | Group ID and version | Records names, script hashes, original SQL, and when each version was applied |
| `journal` | Group ID | Records a MySQL DDL change whose outcome has not been reconciled |

Normal upgrade and step-based rollback check the version, name, and both script hashes for the applied prefix. A mismatch stops execution. The current checkpoint is the highest applied version of the group. After a successful rollback, the history row for the reverted version is removed.

### Driver transaction boundaries

| Driver | Lock and commit behavior |
| --- | --- |
| PostgreSQL | Uses a group advisory lock and commits each version together with its history update |
| SQLite | Uses `BEGIN IMMEDIATE` to serialize writers and atomically commits the selected group's changes and history |
| MySQL | Uses a named group lock. Data migrations use an InnoDB transaction. DDL uses a durable journal because the database implicitly commits DDL statements |

MySQL writes the journal before executing DDL and clears it in the transaction that records success. An interruption blocks further migrations for that group. `exec repair` compares the live schema with the expected before and after states and reconciles history only when it can identify one of them. [Interrupted MySQL DDL](guide.md#interrupted-mysql-ddl)

## Adopting and rolling back

`init` reads selected live tables and exports complete definitions plus a paired baseline migration. `exec adopt` checks the live schema against the first migration and records the baseline in metadata. A database adopted this way can roll back to that baseline. A new database can build its tables by executing the same baseline with `exec up`. [Existing databases](guide.md#existing-databases)

`exec down --to N` lets an older release target its own checkpoint. It checks the local applied prefix and verifies the archived SQL for the newer versions. It then runs their inverse scripts in descending order. The archived SQL goes through the same parsing and policy checks as the local source. [Rollback](guide.md#rollback)

## Code layout

| Path | Responsibility |
| --- | --- |
| [cmd/dbchange](../cmd/dbchange) | CLI arguments, group selection, and output |
| [runner.go](../runner.go) and [batch.go](../batch.go) | Go API and migration orchestration |
| [internal/source](../internal/source) | Group configuration, migration pairs, and replay |
| [internal/model](../internal/model) | SQL parsing and the in-memory schema model |
| [internal/database](../internal/database) | PostgreSQL, MySQL, SQLite, and their driver interface |
| [internal/store](../internal/store) | History, ownership, plans, execution, and recovery |
| [test/scenarios](../test/scenarios) | Go API tests alongside each scenario's migration files |
