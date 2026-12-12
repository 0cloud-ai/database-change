# 回滚引用不存在的列

版本 2 新增 `status`，回滚却尝试删除不存在的 `missing` 列。

校验和升级都应指出 `0002_status.down.sql` 第 1 行的 `cannot drop column missing`。

测试分别调用无连接池的 `Validate` 和带连接池的 `Up`，并检查 SQLite 文件从未创建。

## Rollback references a missing column

Version 2 adds `status` but its rollback drops `missing`. Both validation and upgrade must identify the rollback file, line 1, and the missing column. The test calls `Validate` without a pool, then `Up` with a fresh SQLite path and checks that no database file was created.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/invalid-down
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
