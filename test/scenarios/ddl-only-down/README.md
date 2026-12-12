# 只允许 DDL 时检查回滚脚本

升级只建表，回滚在 `DROP TABLE` 前额外执行 `DELETE`。组配置开启了 `disableDml`。

只请求升级也要检查回滚脚本，错误应指向 `0001_create.down.sql` 第 1 行。

## Delete blocked in a rollback

The upgrade only creates a table. The rollback deletes a row before dropping the table. Even an upgrade request must reject the delete and identify the rollback file and line.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/ddl-only-down
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
