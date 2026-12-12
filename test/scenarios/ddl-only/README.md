# 只允许 DDL 的完整生命周期

SQLite 的 `billing` 组开启 `disableDml`，版本 1 用 `CREATE TABLE` 和 `DROP TABLE` 成对管理 `invoices`。

验证通过后调用 `Up` 和 `Down`。组的 checkpoint 应先到 1，再回到 0。

测试分别调用无连接池的 `Validate` 和带连接池的 `Up`，并检查 SQLite 文件从未创建。

## DDL-only lifecycle

With `disableDml` enabled, the paired create and drop statements must validate. Applying the group moves its checkpoint to 1 and reversing it returns the checkpoint to 0. The test calls `Validate` without a pool, then `Up` with a fresh SQLite path and checks that no database file was created.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/ddl-only
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
