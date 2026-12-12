# 父子表共享一个 checkpoint

`orders` 组管理 `orders` 和带外键的 `items`。在版本 1 预置一行冲突的子记录，让版本 2 的第一条父表插入成功、第二条子表插入失败。

失败时父表插入也要回滚，checkpoint 停在 1。移除主键冲突并重试后，两张表查询到的组和 checkpoint 都相同。回滚版本 2 后，只有原有的父子记录留在库里。

## Parent and child tables in one group

The child insert fails after the parent insert succeeds. SQLite must undo both changes together. Once the key conflict is resolved, both tables must report the same group and checkpoint. Reversing the seed migration must preserve the unrelated parent and child.

## 从仓库根目录运行 · Run from the repository root

~~~sh
go test -count=1 -v ./test/scenarios/multi-table
~~~

[测试与断言 · Assertions](scenario_test.go) · [迁移文件 · Migrations](migrations/) · [全部场景 · Index](../README.md)
