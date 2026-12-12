# 回滚删除了错误的列

版本 1 已有 `label`，版本 2 新增 `status`。回滚删除 `label`，这条语句可以执行，却留下了错误的结构。

校验应将回滚结果与版本 1 逐项比较，并指出 `0002_status.down.sql` 无法恢复前一版本。

测试分别调用无连接池的 `Validate` 和带连接池的 `Up`，并检查 SQLite 文件从未创建。

## Rollback removes the wrong column

Version 2 adds `status` and rolls back by dropping the existing `label`. The statement is valid in isolation. Comparing the result with version 1 must reject the rollback. The test calls `Validate` without a pool, then `Up` with a fresh SQLite path and checks that no database file was created.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/non-inverse-ddl
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
