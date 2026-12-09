# Go scenario tests

Each scenario directory contains a `scenario_test.go` and its own `migrations/` tree. Open that scenario's Go file to see the calls and expected results beside its SQL. The tests load their local files through `os.DirFS` and call the public Go API. The ordinary `go test ./...` command discovers each scenario.

~~~sh
go test -v ./test/scenarios/...
go test -v ./test/scenarios/ddl-mismatch
~~~

| Scenario | What the test verifies |
| --- | --- |
| `offline` | Validate and inspect all three dialects with a nil database |
| `ddl-only` | Apply and roll back a DDL-only SQLite group |
| `ddl-mismatch`, `missing-ddl` | Reject divergent column definitions and missing table snapshots |
| `missing-down`, `duplicate-version` | Reject an incomplete migration pair or duplicate numeric version |
| `invalid-up`, `invalid-down` | Reject an invalid statement and report its source file |
| `non-inverse-ddl`, `non-inverse-dml` | Reject a rollback that fails to restore the schema or data operation |
| `unsupported-dml`, `ddl-only-dml`, `ddl-only-down` | Reject unsupported data changes and DML on either side of a DDL-only migration |
| `sqlite-rollback` | Roll back from an older release, preserve independently edited rows, and leave the other group's checkpoint intact |
| `ownership-conflict` | Reject overlapping groups when they target the same database |
| `history-drift` | Report a modified script and reject planning, upgrade, and rollback |
| `adoption` | Reject a live schema mismatch, adopt a matching baseline, and keep existing data |
| `servers` | Apply, plan, and roll back changes against PostgreSQL and MySQL |
| `failed-upgrade` | Preserve rows and checkpoint after a database error, including MySQL journal repair and retry |

The offline validation failures also call `Up` with a fresh SQLite path and assert that the database file was never created.

SQLite uses temporary databases. Set `DBCHANGE_POSTGRES_TEST_URL` and `DBCHANGE_MYSQL_TEST_URL` to disposable test databases to run the server cases. The corresponding server subtests are skipped when the URLs are unset.
