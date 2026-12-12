# 两个部署同时迁移同一组

两个独立连接池指向同一个 SQLite 文件。两个部署先分别看到 `0 → 2` 的计划，再通过同一个启动信号并发调用 `ExecuteCommand`。

一次返回 `up`，另一次返回 `none`。最终应只有两条迁移历史、一行 `id=42` 的种子数据，checkpoint 为 2。

## Concurrent deployment

Two connection pools preview the same pending migrations, then launch concurrent deployments against one SQLite file. Exactly one upgrades and the other reports a no-op. Two history records and a single seed row must remain at checkpoint 2.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/concurrent-migrate
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
