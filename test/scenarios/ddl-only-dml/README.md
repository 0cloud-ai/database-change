# 只允许 DDL 时拒绝插入

`disableDml` 已开启。版本 2 给 `invoices` 插入 `id=1`，并提供了对应的删除脚本。

即使插入和删除相互对应，仍应在 `0002_seed.up.sql` 第 1 行报告 `disableDml allows only DDL`。

测试分别调用无连接池的 `Validate` 和带连接池的 `Up`，并检查 SQLite 文件从未创建。

## Insert blocked by DDL-only policy

A reversible insert/delete pair is present in version 2. The group's DDL-only policy must reject the insert on the first line of the upgrade. The test calls `Validate` without a pool, then `Up` with a fresh SQLite path and checks that no database file was created.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/ddl-only-dml
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
