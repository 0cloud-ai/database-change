# 唯一索引创建失败后的恢复

在版本 1 的表中写入两行相同的 `code`，让版本 2 创建唯一索引时失败。MySQL 还会留下中断 journal。

错误应指向版本 2 和对应的升级文件，两行数据和 checkpoint 1 仍在。MySQL 应阻止继续升级，修复预览仅包含清理 journal 的操作。执行修复、删除重复行后可升至 2，再回到 0。

## Failed unique index and retry

Two duplicate codes make a unique index fail. The error identifies the version and source. Both rows and checkpoint 1 survive. On MySQL, planning repair leaves the journal intact, and running repair clears it. After removing the duplicate, upgrade and rollback succeed.

## 从仓库根目录运行 · Run from the repository root

SQLite 使用临时文件。PostgreSQL 和 MySQL 使用专用测试库，缺少相应连接串时只跳过对应的子测试。

SQLite runs locally. Set `DBCHANGE_POSTGRES_TEST_URL` and `DBCHANGE_MYSQL_TEST_URL` to disposable databases to run both server cases.

~~~sh
go test -count=1 -v ./test/scenarios/failed-upgrade
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
