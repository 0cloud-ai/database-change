# 拒绝无法静态证明可逆的更新

`0002_seed.up.sql` 使用 `UPDATE invoices SET id=2`。回滚脚本无法从该语句推导出各行原有的主键。

校验和升级应定位到升级文件第 1 行，报告 `unsupported or statically irreversible operation`。

测试分别调用无连接池的 `Validate` 和带连接池的 `Up`，并检查 SQLite 文件从未创建。

## Unsupported data update

The update overwrites primary keys. The original keys cannot be inferred from the statement. Validation and upgrade must reject line 1 of the upgrade file. The test calls `Validate` without a pool, then `Up` with a fresh SQLite path and checks that no database file was created.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/unsupported-dml
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
