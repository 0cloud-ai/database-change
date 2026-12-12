# 回滚删除了另一行

版本 2 的 `INSERT` 写入 `id=1`，对应的 `DELETE` 条件却是 `id=2`。

表结构一致时仍要检查数据操作的对称性，错误应为 `migration 2 has non-inverse DML on main.invoices`。

测试分别调用无连接池的 `Validate` 和带连接池的 `Up`，并检查 SQLite 文件从未创建。

## Rollback targets a different row

The insert targets ID 1 and the delete targets ID 2. The schema matches, but validation and upgrade must report non-inverse DML for version 2. The test calls `Validate` without a pool, then `Up` with a fresh SQLite path and checks that no database file was created.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/non-inverse-dml
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
