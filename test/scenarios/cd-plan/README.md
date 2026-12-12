# 外部执行器回放 JSON 计划

`billing` 的版本号从 1 跳到 8。测试用独立的 Go 结构体解码 `PlanCommand` 生成的 JSON，在临时 SQLite 库按事务批次绑定参数、检查归属并执行 SQL。

依次执行 `0 → 8 → 1 → 8`，逐步核对表结构、表归属、历史条数和 checkpoint。随后用 dbchange 直接读取 CD 写入的归档回到 1。指定不存在的版本 2 时，规划和执行都应失败。

## CD replay of JSON plans

A fixture-specific SQLite consumer decodes the JSON independently. It applies transactional batches across versions 1 and 8, checking ownership and affected rows. The test verifies live columns and history after each step, rolls back using the CD-written archive, and rejects target 2.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/cd-plan
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
