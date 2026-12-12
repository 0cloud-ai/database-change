# 三种方言的离线校验

`mysql`、`postgres`、`sqlite` 各有一份 `events` 表定义，分别使用各自的自增主键语法。测试给三个 Runner 都传入空连接池。

`Schema` 应返回正确的组名、方言和唯一的 `events` 表。`ValidateAll` 应通过，`Up` 应明确提示需要数据库连接。

## Offline validation across three dialects

Each group declares an `events` table with a dialect-specific auto-generated key. With nil database pools, `Schema` must identify the group, dialect, and table. `ValidateAll` succeeds and `Up` reports that a connection is required.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/offline
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
