# 用旧镜像回滚并核对归档

`billing` 当前版本为 3，[旧镜像](previous-release/migrations/) 只携带版本 1。测试覆盖业务行被修改、回滚归档被篡改、只读导出，以及同库 `accounts` 升级和 `billing` 回滚。

改过的行会使回滚影响 0 行，恢复原值后可用归档回到 1。损坏版本 2 的归档时，预览和执行都必须在撤销版本 3 前失败。导出不会建表或推进 checkpoint，两个组可独立确定方向，重复执行不会再迁移。

## Rollback from a previous release

The old image has only version 1 of `billing`. An edited seed blocks rollback until restored. Corrupting the archived version 2 script must block planning and execution before version 3 is undone. Other tests check read-only export, independent group directions, retries, and a missing target.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/sqlite-rollback
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
