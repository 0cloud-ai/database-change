# 多条 MySQL DDL 在中途被打断

版本 2 用两条 `ALTER TABLE` 增加 `code` 和 `amount`，回滚时按相反顺序删除。测试分别在升级和回滚时写入计划中的 journal，再只执行第一条 DDL 来模拟中断。

结构停在中间时，预览和执行修复都应失败，journal 与原 checkpoint 保留。补完第二条 DDL 后，预览应将历史增删与清理 journal 放进同一事务。执行修复后分别到达版本 2 和 1。

## Interrupted MySQL DDL

For both directions, commit the journal and only the first of two ALTER statements. Repair must reject this intermediate schema and retain the journal. Once the second statement completes, the repair plan must update history and clear the journal atomically, restoring checkpoints 2 and 1 respectively.

## 从仓库根目录运行 · Run from the repository root

需要设置 `DBCHANGE_MYSQL_TEST_URL`，指向专用 MySQL 测试库。未设置时跳过整个测试。

Set `DBCHANGE_MYSQL_TEST_URL` to a disposable MySQL database. The test skips when it is unset.

~~~sh
go test -count=1 -v ./test/scenarios/mysql-repair
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
