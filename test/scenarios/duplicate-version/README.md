# 补零导致版本号重复

`0001_create.up.sql` 和 `1_copy.up.sql` 的文件名不同，但版本号都等于 1。

按数值解析版本号时应拒绝冲突，错误包含 `duplicate or mismatched migration 1`。

测试分别调用无连接池的 `Validate` 和带连接池的 `Up`，并检查 SQLite 文件从未创建。

## Duplicate numeric versions

`0001_create` and `1_copy` both resolve to version 1. The loader must reject the collision before applying either file. The test calls `Validate` without a pool, then `Up` with a fresh SQLite path and checks that no database file was created.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/duplicate-version
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
