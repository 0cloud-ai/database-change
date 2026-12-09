# Scenario tests

Each scenario has a standalone `migrations/` tree and a `run.sh` that exercises the built CLI. The suite builds the binary once and gives each script its own scratch directory.

~~~sh
sh testdata/scenarios/run.sh
sh testdata/scenarios/run.sh ddl-only sqlite-rollback
~~~

| Scenario | Behavior |
| --- | --- |
| `offline` | Validates three dialects without a database, inspects schema JSON, and rejects drift |
| `ddl-only` | Rejects a reversible data migration before database access when `disableDml` is set |
| `sqlite-rollback` | Migrates two groups in one file and rolls back from an old release's scripts |
| `servers` | Applies and rolls back changes using PostgreSQL and MySQL |

For the server scenario, set `DBCHANGE_POSTGRES_TEST_URL` and `DBCHANGE_MYSQL_TEST_URL` to disposable test databases. Unconfigured servers are skipped. Use `DBCHANGE_BIN` to test an already-built binary.
