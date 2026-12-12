# 已发布的脚本被编辑

先用 [已发布版本](published/migrations/) 建表，再切换到只给升级脚本加了一行注释的本地版本。新脚本仍能通过离线校验。

`Status` 应报告校验和不一致，`Plan`、`Up` 和 `Down` 都应拒绝该脚本。切回已发布版本时 checkpoint 仍是 1，历史匹配。

## Edited migration history

Apply the published files, then load a version with a comment added to the upgrade. Offline validation passes. Status must flag the changed checksum and planning, upgrading, and rolling back must fail. The published files still match checkpoint 1.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/history-drift
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
