# 缺少回滚脚本

版本 1 提供了建表脚本和完整 DDL，却缺少 `0001_create.down.sql`。

即使只请求升级，仍应报告 `migration 1 requires an up and down file`。

测试分别调用无连接池的 `Validate` 和带连接池的 `Up`，并检查 SQLite 文件从未创建。

## Missing rollback script

Version 1 has a create script and a matching snapshot. Both validation and upgrade must reject the missing rollback file. The test calls `Validate` without a pool, then `Up` with a fresh SQLite path and checks that no database file was created.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/missing-down
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
