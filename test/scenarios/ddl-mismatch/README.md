# 默认值与目标 DDL 不一致

版本 2 给 `invoices.status` 设置默认值 `pending`，而 `ddl/invoices.sql` 写的是 `wrong`。两份 SQL 单独看都合法。

`Validate`、`Up`、`PlanCommand` 和 `ExecuteCommand` 都应报告 `changes and ddl disagree` 并指出 `main.invoices` 的 `status` 列。

测试分别调用无连接池的 `Validate` 和带连接池的 `Up`，并检查 SQLite 文件从未创建。

## Default value drift

Version 2 sets the default to `pending` while the snapshot declares `wrong`. Validation, upgrade, planning, and execution must all identify the divergent `status` column. The test calls `Validate` without a pool, then `Up` with a fresh SQLite path and checks that no database file was created.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/ddl-mismatch
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
