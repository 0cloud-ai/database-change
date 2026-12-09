# database-change 设计文档

database-change 是用 Go 编写的 PostgreSQL 迁移工具，提供 CLI 和 Go 库。一个数据库可以由多个应用共享。每个应用按业务边界将一张或多张表组成**表集合**，每次明确指定要升级或回滚的集合。迁移版本、已应用历史和执行锁都以集合为单位。

## 首版范围

- 支持 PostgreSQL 16–18。CLI 从本地目录读取 SQL，Go 库通过 `io/fs.FS` 支持本地目录和 `embed.FS`。
- 用 **Diff SQL** 记录各版本的升级和回滚，用 **Table SQL** 展示每张表当前完整的目标 DDL。两类文件一起纳入版本控制。
- 首版支持事务内的表结构变更和集合内的数据变更。MySQL、SQLite、远程迁移源、非事务 DDL、已有数据库的迁移历史导入，以及自动编排不同集合之间的升级顺序留待后续版本。
- Diff SQL 沿用 `golang-migrate` 的 `.up.sql` 和 `.down.sql` 文件命名，数据库中的迁移历史按集合独立管理。 [golang-migrate](https://github.com/golang-migrate/migrate)

## 表集合与目录

集合 ID 在同一个数据库内唯一且固定。一张表用 `schema.table` 标识，只能登记到一个集合。一张独立演进的表可以单独建集合。多个应用共享同一张表时，由该表所属的集合统一迁移。以下示例中，`accounts` 和 `billing` 在同一个数据库的 `public` schema 下各自从 `0001` 开始。

~~~text
migrations/
  accounts/
    collection.json
    diff/
      0001_create_accounts.up.sql
      0001_create_accounts.down.sql
    tables/
      public.accounts.sql
  billing/
    collection.json
    diff/
      0001_create_billing.up.sql
      0001_create_billing.down.sql
      0002_add_invoice_status.up.sql
      0002_add_invoice_status.down.sql
    tables/
      public.invoices.sql
      public.invoice_items.sql
~~~

`migrations/billing/collection.json` 声明集合及其表名。

~~~json
{
  "id": "billing",
  "tables": ["public.invoices", "public.invoice_items"],
  "retired_tables": []
}
~~~

集合 ID 必须与目录名一致。首版的集合 ID、schema 名和表名均使用小写字母开头，后续字符可为小写字母、数字和下划线，各部分限 63 字节。目标 schema 由部署方预先建立，`dbchange` schema 专用于迁移元数据。

- `tables` 列出最新版本应存在的表，每张表都有一份 Table SQL。新增表时，将表名加入清单，并用 Diff SQL 创建表。
- `retired_tables` 保留已删除或改名前的表名。删表时提交删除和恢复所需的 Diff SQL，把表名移入 `retired_tables`，并删除对应的 Table SQL。改名时保留旧名的归属，加入新名。
- 两个列表合起来定义集合可管理的历史表名。登记过的名字不能从清单中移除，也不能转给另一集合。即使回滚到零版本，表名归属仍然保留，以便重新升级。

例如，`accounts` 已升到版本 `5`，`billing` 已升到版本 `2`。回滚 `billing` 一步只执行其版本 `2` 的回滚 SQL，结果为 `accounts=5`、`billing=1`。

## Diff SQL 与 Table SQL

| 文件 | 内容 | 何时使用 |
| --- | --- | --- |
| `diff/<version>_<name>.up.sql` | 某个版本的正向变更 | `up` 按版本升序执行 |
| `diff/<version>_<name>.down.sql` | 同一版本的回滚操作 | `down` 按版本降序执行 |
| `tables/<schema>.<table>.sql` | 一张表在集合最新版本下的完整 DDL | 查看目标结构、静态校验和 CI 核验 |

每次修改表结构，同一个代码变更须同时提交成对的 Diff SQL 和更新后的 Table SQL。纯数据迁移可沿用原有 Table SQL。提交迁移后，Diff SQL 两个方向的内容按版本固定，历史表分别保存其 SHA-256。Table SQL 随集合的最新结构更新。

例如，`billing/diff/0002_add_invoice_status.up.sql` 记录版本 `2` 增加字段的动作。

~~~sql
ALTER TABLE public.invoices ADD COLUMN status text NOT NULL DEFAULT 'pending';
~~~

对应的 `down.sql` 执行 `ALTER TABLE public.invoices DROP COLUMN status;`。`billing/tables/public.invoices.sql` 展示最新版本的整张表。

~~~sql
CREATE TABLE public.invoices (
    id bigint PRIMARY KEY,
    status text NOT NULL DEFAULT 'pending'
);
~~~

版本号是集合内唯一、可存入 PostgreSQL `BIGINT` 的正整数，允许跳号，按数值排序。`0001` 与 `1` 是同一版本。同一版本必须有同名的两个方向。缺少配对、目标文件与清单不符、脚本为空或无法读取时，校验失败。执行前读取并校验 Diff SQL 的原始字节，实际执行复用同一份内容。

## 静态解析与结构核验

静态解析器使用 PostgreSQL 语法生成 AST，从 Table SQL 提取规范化的表结构模型，供 `schema`、`validate` 和 CI 使用。模型保留列顺序、类型、默认值、可空性、标识列、主键、唯一约束、检查约束、外键和索引。一个 Table SQL 文件包含一条与文件名对应的 `CREATE TABLE`，以及归属于该表的索引和约束语句。外键单独写成 `ALTER TABLE ... ADD CONSTRAINT`，因此可以先创建集合里的所有表，再建立互相引用的外键。解析器无法识别或模型尚未支持的结构会报告文件和位置。首个候选是 `pg_query_go`，它调用 PostgreSQL 的语法解析器，构建需要 CGO。解析依赖封装在内部包，选定版本前用支持范围内的 PostgreSQL 脚本验证。 [pg_query_go](https://github.com/pganalyze/pg_query_go)

解析器也分析 Diff SQL 中的语句和写入目标。它识别注释、字面量和 dollar-quoted 字符串，使用 AST 的语句位置取得原始 SQL。明确的表写入目标必须在集合清单内。索引等派生对象按所属表校验，需要查询 PostgreSQL catalog 时，在执行该语句前核实。首版拒绝显式事务控制、无法判定写入目标的语句、跨集合的外键或分区关系，以及可能移除其他集合对象的 `DROP ... CASCADE`。已有触发器或函数可能带来间接写入，部署时应给各集合的迁移角色分配相应的对象权限，并由维护者审阅脚本。

`validate` 离线检查命名、清单、配对、SQL 语法和可以静态确定的归属。它不执行 SQL。`schema` 读取 Table SQL 并输出最新目标结构，同时支持 JSON。实际数据库可能停在某个中间版本，`status` 从数据库读取该集合的已应用版本。

CI 使用两个同版本的临时 PostgreSQL 数据库核验最新结构。第一个从零版本执行集合的全部 `up`，第二个根据 Table SQL 文件依次创建表、索引和外键。然后从两边的 PostgreSQL catalog 提取同一组结构字段，按表、列、约束和索引比较。使用同版本 PostgreSQL 规范化类型、默认值及表达式，避免仅因 SQL 表达格式不同就误报。比较覆盖目标表的缺失和多出，排除迁移元数据。CI 检查结构变更是否随新增 Diff SQL 提交，并将发布过的 Diff SQL 与基准分支比较。测试还会逐步回滚 Diff SQL，与正向执行时保存的各版本表结构比较，再重新升级。生产环境中的升级和回滚只执行 Diff SQL。

## CLI 与 Go 库

CLI 通过 `--collection` 指定操作对象，默认迁移根目录为 `./migrations`，可用 `--dir` 覆盖。连接数据库的命令从 `DATABASE_URL` 读连接串。

| 命令 | 行为 |
| --- | --- |
| `dbchange --collection billing create add_invoice_status` | 在集合的 `diff/` 下生成一对 SQL 模板 |
| `dbchange --collection billing validate` | 离线校验该集合的清单和两类 SQL |
| `dbchange --collection billing schema [--json]` | 输出按 Table SQL 解析出的最新表结构 |
| `dbchange --collection billing status [--json]` | 显示集合的已应用、待应用与历史不一致的版本 |
| `dbchange --collection billing plan up [--steps N]` | 预览该集合的升级顺序 |
| `dbchange --collection billing up [--steps N]` | 升级该集合的全部或最多 N 个待应用版本 |
| `dbchange --collection billing plan down --steps N` | 预览该集合的回滚顺序 |
| `dbchange --collection billing down --steps N` | 回滚该集合最近应用的 N 个版本 |

`create` 默认用 UTC 秒级时间生成版本，也接受 `--version`。发号和写入在集合目录的文件锁下进行。版本须大于该集合现有的最大版本，文件用独占创建，创建失败时只清理当次生成的文件。进程中断留下的半对文件由 `validate` 报出。

显式传入的步数必须是正整数。无待应用版本时，`up` 成功退出。回滚数量超过该集合的已应用版本数时，执行前报错。`status` 和 `plan` 在 `REPEATABLE READ READ ONLY` 事务中查看数据库快照，执行命令持锁后重新校验状态。CLI 结果带集合 ID，失败时报告集合、版本、方向、文件名和 SQLSTATE（如有）。默认日志省略连接串、完整 SQL 和可能含有业务数据的数据库错误详情。退出码 `0` 表示成功，`2` 表示参数错误，`1` 表示其他失败。

Go 根包 `dbchange` 通过 `New(source fs.FS, pool *pgxpool.Pool, opts Options) (*Runner, error)` 创建执行器。`Options.Collection` 必填，`source` 指向迁移根目录，连接池生命周期由调用方管理。CLI 和库共用同一个解析器、计划和执行器。涉及 I/O 的操作接受 `context.Context`。

~~~go
func (r *Runner) Validate(ctx context.Context) error
func (r *Runner) Schema(ctx context.Context) (Schema, error)
func (r *Runner) Status(ctx context.Context) (Status, error)
func (r *Runner) Plan(ctx context.Context, direction Direction, steps int) (Plan, error)
func (r *Runner) Up(ctx context.Context, steps int) error
func (r *Runner) Down(ctx context.Context, steps int) error
~~~

Go 接口的正向 `steps == 0` 表示全量升级，回滚需要正数。执行错误可区分文件校验失败、归属冲突、历史不一致、锁超时和提交结果未知。首版采用 `pgx/v5`，目录划分如下。

~~~text
cmd/dbchange/        CLI
internal/source/    集合清单、Diff SQL 文件和 Table SQL 文件
internal/schema/    PostgreSQL 静态解析与表结构模型
internal/postgres/  表归属、版本历史、锁与事务
runner.go           Go API、迁移计划与执行编排
docs/design.md      本文
~~~

## 历史、并发与恢复

所有元数据存放在 PostgreSQL 的 `dbchange` schema。

| 表 | 主键 | 内容 |
| --- | --- | --- |
| `dbchange.collections` | `collection_id` | 已登记的表集合 |
| `dbchange.table_owners` | `(schema_name, table_name)` | 表名所属的集合，包括为未来迁移和回滚保留的表名 |
| `dbchange.migration_history` | `(collection_id, version)` | 版本名、两个方向的 SHA-256 和应用时间 |

每个集合已应用的版本必须与自身 Diff SQL 排序后的前缀一致。删改已应用的 Diff SQL、校验和变化，或在前缀中插入旧版本，都会阻止执行。当前 checkpoint 由该集合历史中的最大版本得出，历史为空时表示尚未应用迁移。

1. 执行器先校验文件和参数。元数据缺失时，使用单独的数据库级事务锁初始化它，持锁后再次检查 schema 和表是否已由其他进程创建。初始化事务结束即释放该锁。后续迁移批次使用各自集合的会话级 advisory lock。集合锁键来自 `dbchange:collection:<id>` 的 SHA-256 前 8 字节，以大端有符号整数解释。初始化锁与集合锁使用 PostgreSQL 的两种独立键空间。 [PostgreSQL advisory locks](https://www.postgresql.org/docs/current/explicit-locking.html#ADVISORY-LOCKS)
2. 在专用连接上持有集合锁，重新读取归属与历史。存在待执行版本时，`up` 在单个事务中按限定表名排序登记新表名。唯一主键保证两个集合同时登记同一张表时，至多有一个成功，另一方在执行迁移 SQL 前报错。`down` 使用既有登记。已提交的归属在迁移失败时保留，重试时可复用。获取执行锁及登记时的归属争用都有可取消的超时，默认 30 秒。
3. 逐个版本执行。每个版本的 Diff SQL 和历史改动使用同一事务，`up` 插入历史行，`down` 删除历史行。事务失败时回滚当前版本并停止，之前已提交的版本保留。不同集合可以并发执行，PostgreSQL 仍负责各自 DDL 涉及的对象锁。
4. 结束或取消时，用独立的限时上下文回滚未结束的事务并释放集合锁。若无法确认解锁，就关闭并移出该连接。连接应直连 PostgreSQL，或经过保证同一后端会话的代理。

连接在 `COMMIT` 时断开，命令报告提交结果未知并停止批次。先对同一集合运行 `status` 确认历史，再决定是否重跑。出现版本校验和不一致时，恢复已发布的 Diff SQL 并核对实际结构后再继续。

## 实现与验收

1. 实现集合清单、版本配对及 SQL 解析。验收覆盖一表一集合、同库两个集合使用相同版本、限定表名冲突、改名及退役表、缺失 Table SQL、索引和外键解析。
2. 实现归属登记、每集合的历史和事务执行。真实数据库测试包括两个集合并行迁移、同一集合并发只执行一次、同表争抢时一方在执行前失败、回滚一个集合后其他集合的历史保持原版本。
3. 实现 CLI 和 Go 库入口、静态 `schema` 输出及 CI 结构核验。用新增列、索引和约束的例子检查 Diff SQL 与 Table SQL 一致。表结构未同步、索引缺失、历史 Diff 被修改、中途失败及提交响应丢失都应产生可定位的错误。
