# 纳管现有表并保护基线

现有 `invoices` 表里有 `id=42`，但缺少基线要求的 `status` 列。首次纳管应失败。补列后再次检查结构，连续纳管两次。另一条测试先用 `PlanCommand` 预览纳管。

预览不会创建元数据表，计划不含业务迁移语句。重复纳管后基线和 checkpoint 都是 1，已有行保留。按步回滚和 `migrate` 到 0 都应被基线拦截。

## Adoption and rollback floor

An existing invoice survives a failed adoption, a schema correction, and repeated adoption. Preview must leave metadata absent and exclude application migrations. A second preview after adoption is empty. Both step-based rollback and targeting zero must respect baseline 1.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/adoption
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
