# Go 场景测试 · Go scenario tests

每个场景都有独立的 `scenario_test.go`、`migrations/` 目录和中英文 README。点击场景名可查看测试前提、触发条件、预期结果和单独运行的命令。

Each scenario has a bilingual README, a local `migrations/` tree, and a `scenario_test.go` file with its own assertions. The tests use the public Go API and load SQL through `os.DirFS`.

~~~sh
go test -race -count=1 -v ./test/scenarios/...
go test -count=1 -v ./test/scenarios/ddl-mismatch
~~~

SQLite 使用临时文件。服务端测试会修改数据库，请将 `DBCHANGE_POSTGRES_TEST_URL` 和 `DBCHANGE_MYSQL_TEST_URL` 指向专用测试库。缺少连接串时对应测试会显示 `SKIP`。

SQLite uses temporary files. Set the two URLs above to disposable PostgreSQL and MySQL databases. The corresponding tests skip when a URL is unset.

## 部署与恢复 · Deployment and recovery

| 场景 · Scenario | 检查内容 | What it covers |
| --- | --- | --- |
| [`cd-plan`](cd-plan/README.md) | 外部执行器回放 JSON 计划 | CD replay of JSON plans |
| [`multi-table`](multi-table/README.md) | 父子表共享一个 checkpoint | Parent and child tables in one group |
| [`concurrent-migrate`](concurrent-migrate/README.md) | 两个部署同时迁移同一组 | Concurrent deployment |
| [`batch-retry`](batch-retry/README.md) | 批量预检失败与部分成功后的重试 | Batch preflight and retry |
| [`sqlite-rollback`](sqlite-rollback/README.md) | 用旧镜像回滚并核对归档 | Rollback from a previous release |
| [`mysql-repair`](mysql-repair/README.md) | 多条 MySQL DDL 在中途被打断 | Interrupted MySQL DDL |
| [`failed-upgrade`](failed-upgrade/README.md) | 唯一索引创建失败后的恢复 | Failed unique index and retry |
| [`servers`](servers/README.md) | PostgreSQL 和 MySQL 迁移生命周期 | Server migration lifecycle |
| [`adoption`](adoption/README.md) | 纳管现有表并保护基线 | Adoption and rollback floor |
| [`ownership-conflict`](ownership-conflict/README.md) | 同库内两个组声明同一张表 | Conflicting ownership |
| [`history-drift`](history-drift/README.md) | 已发布的脚本被编辑 | Edited migration history |

## 文件与迁移校验 · Migration validation

| 场景 · Scenario | 检查内容 | What it covers |
| --- | --- | --- |
| [`offline`](offline/README.md) | 三种方言的离线校验 | Offline validation across three dialects |
| [`ddl-only`](ddl-only/README.md) | 只允许 DDL 的完整生命周期 | DDL-only lifecycle |
| [`ddl-mismatch`](ddl-mismatch/README.md) | 默认值与目标 DDL 不一致 | Default value drift |
| [`missing-ddl`](missing-ddl/README.md) | 建表后遗漏完整表定义 | Missing table snapshot |
| [`missing-down`](missing-down/README.md) | 缺少回滚脚本 | Missing rollback script |
| [`duplicate-version`](duplicate-version/README.md) | 补零导致版本号重复 | Duplicate numeric versions |
| [`invalid-up`](invalid-up/README.md) | 升级脚本的引号未闭合 | Unterminated string in an upgrade |
| [`invalid-down`](invalid-down/README.md) | 回滚引用不存在的列 | Rollback references a missing column |
| [`non-inverse-ddl`](non-inverse-ddl/README.md) | 回滚删除了错误的列 | Rollback removes the wrong column |
| [`non-inverse-dml`](non-inverse-dml/README.md) | 回滚删除了另一行 | Rollback targets a different row |
| [`unsupported-dml`](unsupported-dml/README.md) | 拒绝无法静态证明可逆的更新 | Unsupported data update |
| [`ddl-only-dml`](ddl-only-dml/README.md) | 只允许 DDL 时拒绝插入 | Insert blocked by DDL-only policy |
| [`ddl-only-down`](ddl-only-down/README.md) | 只允许 DDL 时检查回滚脚本 | Delete blocked in a rollback |

在预期校验失败的场景中，测试还会用全新的 SQLite 路径调用 `Up` 并确认未创建数据库文件。

Negative validation cases also call `Up` with a fresh SQLite path and check that validation fails before a database file is created.
