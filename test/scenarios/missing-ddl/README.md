# 建表后遗漏完整表定义

版本 1 创建了 `invoices`，但组内缺少对应的 `ddl/invoices.sql`。

校验和升级应报告 `unexpected table main.invoices`，定位到重放结果里多出的表。

测试分别调用无连接池的 `Validate` 和带连接池的 `Up`，并检查 SQLite 文件从未创建。

## Missing table snapshot

Version 1 creates `invoices` without a matching snapshot. Validation and upgrade must identify `main.invoices` as an unexpected table. The test calls `Validate` without a pool, then `Up` with a fresh SQLite path and checks that no database file was created.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/missing-ddl
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
