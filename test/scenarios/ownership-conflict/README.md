# 同库内两个组声明同一张表

`accounts` 和 `billing` 都声明 `main.invoices`。先一起离线校验，再连接同一 SQLite 库进行批量规划，最后让 `accounts` 单独建表。

离线校验通过，共库预检拒绝重叠。`accounts` 登记归属后，`billing` 单独升级也应被拒绝，两个组的 checkpoint 分别是 1 和 0。

## Conflicting ownership

Both groups declare `main.invoices`. Offline validation succeeds. Planning against one database must detect the conflict. Once `accounts` claims the table, `billing` cannot claim it and has no applied history.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/ownership-conflict
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
