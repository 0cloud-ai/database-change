# 升级脚本的引号未闭合

`0001_create.up.sql` 的默认值缺少结束引号，解析器无法确定字符串的结束位置。

错误应包含 `0001_create.up.sql: line 1` 和 `unfinished quoted token`，便于直接找到出错位置。

测试分别调用无连接池的 `Validate` 和带连接池的 `Up`，并检查 SQLite 文件从未创建。

## Unterminated string in an upgrade

The default value in the create script lacks its closing quote. Both entry points must identify line 1 of the upgrade file and the unfinished quoted token. The test calls `Validate` without a pool, then `Up` with a fresh SQLite path and checks that no database file was created.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/invalid-up
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
