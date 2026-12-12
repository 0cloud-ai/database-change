# 批量预检失败与部分成功后的重试

第一条测试让中间组 `billing` 的建表操作与已有表冲突。第二条测试在最后一组 `reports` 的历史记录中修改回滚校验和。

运行时冲突应保留已完成的 `accounts`，撤销 `billing` 的归属登记并列出未开始的 `reports`。解决冲突重试时，首组历史不变。若预检发现末组历史漂移，连首组的表也不能创建。

## Batch preflight and retry

A runtime collision in the middle group leaves the first group committed and the last unstarted. Retry must skip the completed group without rewriting its history. A separate checksum mismatch in the last group must stop preflight before any earlier group is applied.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/batch-retry
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
