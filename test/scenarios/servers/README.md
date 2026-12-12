# PostgreSQL 和 MySQL 迁移生命周期

两个方言各自建表并增加 `status` 列。测试从版本 1 导出剩余变更，完成升级后按步回滚，再按目标版本迁移。

导出只选择版本 2，预览后 checkpoint 仍为 1。MySQL 的 journal、DDL、历史写入和 journal 清理应按正确的事务边界排列。回滚顺序为 2、1，按目标版本迁移的 checkpoint 依次为 2、1、0。

## Server migration lifecycle

Each server creates a table, previews the remaining column addition, applies it, and rolls back versions 2 and 1. MySQL must journal DDL around the nontransactional batch. Target-based migration then visits checkpoints 2, 1, and 0.

## 从仓库根目录运行 · Run from the repository root

将 `DBCHANGE_POSTGRES_TEST_URL` 和 `DBCHANGE_MYSQL_TEST_URL` 指向各自的专用测试库。缺少哪个连接串，就跳过对应的子测试。

Use disposable PostgreSQL and MySQL databases. Each server subtest skips when its URL is unset.

~~~sh
go test -count=1 -v ./test/scenarios/servers
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
