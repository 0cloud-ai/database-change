# database-change 设计文档

database-change 是用 Go 编写的 PostgreSQL 迁移工具，提供 CLI 和 Go 库。一个数据库可以由多个应用共享。每个应用按业务边界将一张或多张表组成**表集合**，每次明确指定要升级或回滚的集合。迁移版本、已应用历史和执行锁都以集合为单位。

## 首版范围

- 支持 PostgreSQL 16–18。CLI 从本地目录读取 SQL，Go 库通过 `io/fs.FS` 支持本地目录和 `embed.FS`。
- 用 **Diff SQL** 记录各版本的升级和回滚，用 **Table SQL** 展示每张表当前完整的目标 DDL。两类文件一起纳入版本控制，`validate` 在离线环境验证两者的结构一致性。
- 首版支持事务内的表结构变更、能静态确认可逆的集合内数据变更，以及从现有表结构开始纳管。MySQL、SQLite、远程迁移源、非事务 DDL、迁移旧工具的历史记录和跨集合的自动升级编排留待后续版本。
- Diff SQL 沿用 `golang-migrate` 的 `.up.sql` 和 `.down.sql` 文件命名，数据库中的迁移历史按集合独立管理。 [golang-migrate](https://github.com/golang-migrate/migrate)

## 表集合与目录

集合用目录表示，目录名就是集合 ID。项目可以直接使用一个集合目录，也可以把多个集合放在同一个迁移根目录下。`ddl/` 下每个 SQL 文件对应一张表，文件名采用 `<schema>.<table>.sql`。`changes/` 保存这个集合的逐版升级和回滚 SQL。以下两个集合在同一个数据库下各自从 `0001` 开始。

~~~text
migrations/
  accounts/
    changes/
      0001_create_accounts.up.sql
      0001_create_accounts.down.sql
    ddl/
      public.accounts.sql
  billing/
    collection.json
    changes/
      0001_create_billing.up.sql
      0001_create_billing.down.sql
      0002_add_invoice_status.up.sql
      0002_add_invoice_status.down.sql
    ddl/
      public.invoices.sql
      public.invoice_items.sql
~~~

集合 ID 在同一个数据库内唯一且固定。首版的集合 ID、schema 名和表名均以小写字母开头，后续字符可为小写字母、数字和下划线，各部分限 63 字节。目标 schema 由部署方预先建立，`dbchange` schema 专用于迁移元数据。

新增表时，在 `ddl/` 加入该表的完整 DDL，并在 `changes/` 添加建表和回滚脚本。删表时，删除对应的 DDL 文件，并提交删表和恢复脚本。改名时，随迁移更新 DDL 文件名和其中的表名。最新版本没有表的集合可以省略空的 `ddl/` 目录。

集合目录可以包含可选的 `collection.json`，用于声明 SQL 方言。省略文件时默认 `postgres`，首版支持该方言。离线命令先从配置确定解析器，在线命令还会检查目标数据库的方言。将来增加 MySQL 时，按集合的声明选择解析器；一次在线批量操作只面向同一个目标数据库。

~~~json
{
  "dialect": "postgres"
}
~~~

每个表名只能由一个集合登记。多个应用共用一张表时，由该表所属的集合统一迁移。已删除或改名前的表名由历史变更推导并保留归属，供从零升级或回滚时使用。例如，`accounts` 已升到 `5`，`billing` 已升到 `2`，回滚 `billing` 一步后的 checkpoint 为 `accounts=5`、`billing=1`。

## Diff SQL 与 Table SQL

| 文件 | 内容 | 何时使用 |
| --- | --- | --- |
| `changes/<version>_<name>.up.sql` | 某个版本的正向变更 | `up` 按版本升序执行 |
| `changes/<version>_<name>.down.sql` | 同一版本的回滚操作 | `down` 按版本降序执行 |
| `ddl/<schema>.<table>.sql` | 一张表在集合最新版本下的完整 DDL | 查看目标结构、静态校验和 CI 核验 |

每次修改表结构，同一个代码变更须同时提交成对的 Diff SQL 和更新后的 Table SQL。通过可逆性校验的纯数据迁移可沿用原有 Table SQL。提交迁移后，Diff SQL 两个方向的内容按版本固定，历史表分别保存其 SHA-256。Table SQL 随集合的最新结构更新。

例如，`billing/changes/0002_add_invoice_status.up.sql` 记录版本 `2` 增加字段的动作。

~~~sql
ALTER TABLE public.invoices ADD COLUMN status text NOT NULL DEFAULT 'pending';
~~~

对应的 `down.sql` 执行 `ALTER TABLE public.invoices DROP COLUMN status;`。`billing/ddl/public.invoices.sql` 展示最新版本的整张表。

~~~sql
CREATE TABLE public.invoices (
    id bigint PRIMARY KEY,
    status text NOT NULL DEFAULT 'pending'
);
~~~

版本号是集合内唯一、可存入 PostgreSQL `BIGINT` 的正整数，允许跳号，按数值排序。`0001` 与 `1` 是同一版本。同一版本必须有同名的两个方向。缺少配对、脚本为空或无法读取时，校验失败。执行前读取并校验 Diff SQL 的原始字节，实际执行复用同一份内容。

## 首次纳管现有表

集合目录确定集合 ID。首次从现有 PostgreSQL 导出时，通过 `--table` 逐一指定要纳管的限定表名。这样同一个数据库中的其他应用表可继续独立管理。集合目录可以提前创建，`init` 在目录中生成首次纳管所需的文件。

~~~bash
dbchange --dir ./migrations/billing init \
  --table public.invoices \
  --table public.invoice_items
dbchange --dir ./migrations/billing validate
dbchange --dir ./migrations/billing adopt --version 0001
~~~

1. **`init` 导出结构。** 在只读的 `REPEATABLE READ` 事务中读取指定表的 PostgreSQL catalog，生成 `migrations/billing/ddl/<schema>.<table>.sql` 和 `migrations/billing/changes/0001_baseline.up.sql`、`0001_baseline.down.sql`。基线的正向脚本使用普通 `CREATE TABLE`，可在空库建立这些表，已有表时由 PostgreSQL 报错。逆向脚本撤销本次建表。生成时按依赖顺序处理表、约束和索引，遇到跨集合依赖或无法完整表达的结构时报告对象。导出仅包含结构，现有业务数据留在原数据库。文件写入前先通过离线校验，已有迁移文件时退出。
2. **`validate` 验证生成结果。** 从空结构叠加基线，确认各表与 `ddl/` 一致，并验证基线的逆向脚本能恢复空结构。生成文件可以先提交审查，再在实际要纳管的数据库上登记。
3. **`adopt --version 0001` 登记当前状态。** 该命令只接受集合第一个纯结构版本。执行器持有集合锁，在一个事务内锁定所选表以防止并发 DDL，读取实际结构并与该基线的推导结果比较，再登记表归属和迁移历史。它把已存在的表记为达到基线版本，数据库写入限于 dbchange 元数据。结构不符、表已属于其他集合或已有冲突历史时，整次登记失败。相同基线及校验和的重复登记返回已纳管。

纳管完成后，现有数据库只能回滚到基线版本。新数据库可以通过 `up` 实际执行基线脚本，并按正常的迁移规则回滚。原数据库从基线开始记录 dbchange 历史。

## 离线结构校验

`validate` 只使用集合的 `changes/` 和 `ddl/`。命令在内存中从空结构叠加变更，并把结果与每张表的完整定义比较。校验通过需要每一对 `up.sql` 和 `down.sql` 都有效、每个版本都能恢复原结构，且最新结构与 `ddl/` 一致。在构建镜像或准备数据库之前就可以运行这项检查。

1. **解析 DDL。** 静态解析器将 PostgreSQL SQL 转成 AST，读取 `ddl/` 中每张表的完整定义，生成目标结构模型。每个文件有一条与文件名对应的 `CREATE TABLE`，也可以包含该表的索引和约束。集合内的跨表外键写成单独的 `ALTER TABLE ... ADD CONSTRAINT`，在所有表就绪后解析引用。
2. **叠加正向变更。** 从空结构开始，按版本号和文件内语句顺序，将每个 `up.sql` 的结构操作应用到同一种模型中。首版覆盖建表、删表、改名，以及列、约束和索引的常用变更，同时记录每个版本应用前的结构和历史表名。两个方向的每条语句都检查 SQL 语法、支持范围、对象归属和该位置的对象依赖。例如，引用尚未创建的表或已删除的列会导致校验失败。
3. **逐项对比。** 按 `schema.table` 比较表、列顺序、类型、默认值、可空性、标识列、约束和索引。通过 AST 统一排版、可确定的类型别名和定义顺序等差异，保留有结构意义的顺序。默认值、检查条件和索引表达式按规范化 AST 比较。漏写 DDL、多出的表、字段定义不一致等错误会报告对象、具体差异和能追溯到的文件位置。
4. **逐版本校验回滚。** 对每个版本，先保存执行 `up.sql` 前的模型，再从该版本升级后的模型副本执行 `down.sql`。回滚后的表、列、约束和索引必须与该版本升级前一致。两份脚本的 DML 还要通过下文的逆操作检查。

例如，`0002_add_invoice_status.up.sql` 给 `public.invoices.status` 设置了 `DEFAULT 'pending'`。如果 `ddl/public.invoices.sql` 中该列缺少默认值，`validate` 会指出该列在 `changes/` 的推导结果与目标 DDL 不同，并返回退出码 `1`。

SQL 解析和内存结构变更分别处理。首个解析器候选是基于 PostgreSQL 语法并需要 CGO 的 `pg_query_go`。首版对没有实现静态语义的 DDL、动态 SQL、无法确定写入目标的语句、跨集合的外键或分区关系，以及可能影响其他集合的 `DROP ... CASCADE` 报错。应用 SQL 前仍要核对数据库中的表归属和每个版本的执行历史，必要时查询 PostgreSQL catalog 验证索引等派生对象的归属。通过静态校验后，PostgreSQL 仍负责判断实际记录是否满足约束。 [pg_query_go](https://github.com/pganalyze/pg_query_go)

### 数据变更的可逆性

`validate` 逐版本比较两份脚本里的 DML。同一版本的写入要在另一方向按反序逐条找到可静态确认的逆操作。任何一条无法配对，整次校验就失败，输出集合、版本、方向、文件和语句位置。表结构恢复不会重建已经删除的业务数据，因此 DDL 比对只证明结构对称。

首版允许一种可明确验证的写入。正向使用普通 `INSERT ... VALUES` 插入一条字面量记录，显式给出完整主键和所有列的值。已有主键冲突时，插入失败。反向用 `DELETE` 限定同一主键，并核对整条记录仍与插入值相符。校验器依据该版本的表结构识别主键，例如 `code` 为主键时允许以下脚本对。

~~~sql
-- up.sql
INSERT INTO public.invoice_statuses (code, label) VALUES ('pending', '待处理');

-- down.sql
DELETE FROM public.invoice_statuses
WHERE code = 'pending' AND label IS NOT DISTINCT FROM '待处理';
~~~

`UPDATE`、正向 `DELETE`、`TRUNCATE`、`INSERT ... SELECT`、`ON CONFLICT` 和依赖运行时数据的写入都超出首版可判定范围。例如，把所有账单的状态更新为 `paid` 会丢失每一行原来的状态，仅靠两份脚本无法推导出逆操作。

执行时，在迁移事务先锁定目标表，再核实主键约束，并检查实际库中是否存在会产生附带写入的触发器、规则或级联外键。条件不满足时中止。允许的插入和回滚删除都必须恰好影响一行。如果记录已被应用修改，回滚的完整记录条件匹配不到，当前版本的回滚事务失败，数据库保留其迁移历史。

### 在 Docker CI 中运行

在已安装 `dbchange` 的 Docker 构建阶段复制迁移文件并运行校验。镜像携带多个集合时，将 `--dir` 指向迁移根目录，一次校验其中的所有集合。也可以把路径指向根目录下的某个集合。

~~~dockerfile
COPY migrations/ /app/migrations/
RUN dbchange --dir /app/migrations validate
~~~

`validate` 无需设置 `DATABASE_URL`，也无需启动 PostgreSQL。校验失败时，`RUN` 返回非零状态，镜像构建停止。项目自身的集成测试另在临时 PostgreSQL 中执行相同的迁移，再与 Table SQL 物化出的结构比较，用真实数据库检验内存模型对 PostgreSQL 语义的实现。仓库 CI 还可对照基准分支检查已发布的 `changes/` 是否被改写。

## CLI 与 Go 库

### 通过目录选择集合

CLI 命令通过显式传入的 `--dir` 确定操作范围。直接含有 `ddl/` 或 `changes/` 的目录是单个集合。迁移根目录通过其直接子目录发现集合，扫描只取一层。同时含有自身 `ddl/` 或 `changes/` 目录及其他子集合时，返回目录结构错误。没有发现任何集合时返回参数错误；`init` 可以接受尚未初始化的目标集合目录。

~~~bash
dbchange --dir ./migrations/billing validate
dbchange --dir ./migrations validate
dbchange --dir ./migrations/billing down --steps 1
~~~

需要连接 PostgreSQL 的命令从 `DATABASE_URL` 读连接串。离线命令只读写本地迁移目录，无需配置连接串。

| 命令 | 需要数据库 | 接受迁移根目录 | 行为 |
| --- | --- | --- | --- |
| `create <name>` | 无需 | 否 | 在指定集合的 `changes/` 下生成一对 SQL 模板 |
| `validate` | 无需 | 是 | 核验两个方向的有效性、`ddl/` 一致性和 DML 可逆性 |
| `schema [--json]` | 无需 | 是 | 输出从 `ddl/` 解析出的最新目标结构 |
| `init --table <schema.table>` | 需要，只读 | 否 | 导出指定表的 DDL，生成本地基线脚本 |
| `adopt --version N` | 需要，写元数据 | 否 | 验证现有结构并登记指定集合的基线 |
| `status [--json]` | 需要，只读 | 是 | 读取迁移历史，显示已应用、待应用和历史不一致的版本 |
| `plan up [--steps N]` | 需要，只读 | 是 | 根据实际已应用版本预览升级顺序 |
| `plan down --steps N` | 需要，只读 | 是 | 逐集合预览回滚范围，报告越过基线或步数不足 |
| `up [--steps N]` | 需要，读写 | 是 | 逐集合升级全部或最多 N 个待应用版本，写入历史 |
| `down --steps N` | 需要，读写 | 否 | 回滚指定集合最近应用的 N 个版本，更新历史 |

`create` 默认用 UTC 秒级时间生成版本，也接受 `--version`。发号和写入在集合目录的文件锁下进行。版本须大于该集合现有的最大版本，文件用独占创建，创建失败时只清理当次生成的文件。进程中断留下的半对文件由 `validate` 报出。

显式传入的步数必须是正整数。无待应用版本时，`up` 成功退出。回滚数量超过该集合的已应用版本数时，执行前报错。`status` 和 `plan` 在 `REPEATABLE READ READ ONLY` 事务中查看数据库快照，执行命令持锁后重新校验状态。CLI 结果带集合 ID，失败时报告集合、版本、方向、文件名和 SQLSTATE（如有）。默认日志省略连接串、完整 SQL 和可能含有业务数据的数据库错误详情。退出码 `0` 表示成功，`2` 表示参数错误，`1` 表示其他失败。

### 批量操作

传入迁移根目录时，批量结果按集合 ID 排序并标注集合，JSON 也包含集合 ID。批量 `validate` 会额外检查同一个限定表名是否出现在多个集合的历史中，并汇总校验错误。

在线批量命令先检查所选集合的方言与目标数据库一致。批量 `status` 和 `plan` 使用同一个只读数据库快照。`--steps N` 对每个集合独立计算。例如，`plan down --steps 1` 分别预览每个集合回滚一步，遇到已无可回滚版本的集合时给出该集合的错误。各集合仍使用自己的 checkpoint。

批量 `up` 先执行批量源文件校验，再检查所有选定集合的表归属和数据库历史。全部通过后，按集合 ID 顺序逐个获取集合锁、重新检查并执行。每个版本独立提交。执行中途出错时停止，结果区分已完成的集合、失败的集合及其最后提交的版本，以及尚未执行的集合。再次运行时从各自已提交的位置继续。跨集合有发布顺序要求的应用，按部署顺序显式执行各集合的 `up`。

### Go 库

Go 根包 `dbchange` 通过 `New(source fs.FS, pool *pgxpool.Pool, opts Options) (*Runner, error)` 创建执行器。`Options.Dir` 指定集合在 `source` 中的相对路径，例如嵌入文件系统中的 `migrations/billing`。路径的最后一段就是集合 ID。连接池生命周期由调用方管理。纯离线调用可传入 `nil` 连接池并使用 `Validate` 和 `Schema`。需要数据库的方法在缺少连接池时返回配置错误。Go 执行器以单个集合为单位，CLI 的批量操作逐集合复用同一套解析器、结构模型、计划和执行逻辑。涉及 I/O 的操作接受 `context.Context`。

~~~go
func (r *Runner) Validate(ctx context.Context) error
func (r *Runner) Schema(ctx context.Context) (Schema, error)
func (r *Runner) Status(ctx context.Context) (Status, error)
func (r *Runner) Adopt(ctx context.Context, version int64) error
func (r *Runner) Plan(ctx context.Context, direction Direction, steps int) (Plan, error)
func (r *Runner) Up(ctx context.Context, steps int) error
func (r *Runner) Down(ctx context.Context, steps int) error
~~~

Go 接口的正向 `steps == 0` 表示全量升级，回滚需要正数。执行错误可区分文件校验失败、归属冲突、历史不一致、锁超时和提交结果未知。首版采用 `pgx/v5`，目录划分如下。

~~~text
cmd/dbchange/        CLI
internal/source/    集合目录、变更脚本和表 DDL 文件
internal/schema/    PostgreSQL 静态解析、结构模型与变更叠加校验
internal/postgres/  表归属、版本历史、锁与事务
runner.go           Go API、迁移计划与执行编排
docs/design.md      本文
~~~

## 历史、并发与恢复

所有元数据存放在 PostgreSQL 的 `dbchange` schema。

| 表 | 主键 | 内容 |
| --- | --- | --- |
| `dbchange.collections` | `collection_id` | 已登记的表集合和纳管基线版本（如有） |
| `dbchange.table_owners` | `(schema_name, table_name)` | 表名所属的集合，包括为未来迁移和回滚保留的表名 |
| `dbchange.migration_history` | `(collection_id, version)` | 版本名、两个方向的 SHA-256 和应用时间 |

每个集合已应用的版本必须与自身 Diff SQL 排序后的前缀一致。删改已应用的 Diff SQL、校验和变化，或在前缀中插入旧版本，都会阻止执行。当前 checkpoint 由该集合历史中的最大版本得出，历史为空时表示尚未应用迁移。对纳管过的集合，预览和执行回滚时都检查目标版本是否达到登记的基线。

1. 执行器先校验文件和参数。元数据缺失时，使用单独的数据库级事务锁初始化它，持锁后再次检查 schema 和表是否已由其他进程创建。初始化事务结束即释放该锁。后续迁移批次使用各自集合的会话级 advisory lock。集合锁键来自 `dbchange:collection:<id>` 的 SHA-256 前 8 字节，以大端有符号整数解释。初始化锁与集合锁使用 PostgreSQL 的两种独立键空间。 [PostgreSQL advisory locks](https://www.postgresql.org/docs/current/explicit-locking.html#ADVISORY-LOCKS)
2. 在专用连接上持有集合锁，重新读取归属与历史。存在待执行版本时，`up` 在单个事务中按限定表名排序登记从版本变更推导出的新表名。已登记的历史表名在回滚至零版本后依然保留。唯一主键保证两个集合同时登记同一张表时，至多有一个成功，另一方在执行迁移 SQL 前报错。`down` 使用既有登记。已提交的归属在迁移失败时保留，重试时可复用。获取执行锁及登记时的归属争用都有可取消的超时，默认 30 秒。
3. 逐个版本执行。每个版本的 Diff SQL 和历史改动使用同一事务，`up` 插入历史行，`down` 删除历史行。DML 在提交前还要通过受影响行数检查。事务失败时回滚当前版本并停止，之前已提交的版本保留。不同集合可以并发执行，PostgreSQL 仍负责各自 DDL 涉及的对象锁。
4. 结束或取消时，用独立的限时上下文回滚未结束的事务并释放集合锁。若无法确认解锁，就关闭并移出该连接。连接应直连 PostgreSQL，或经过保证同一后端会话的代理。

连接在 `COMMIT` 时断开，命令报告提交结果未知并停止批次。先对同一集合运行 `status` 确认历史，再决定是否重跑。出现版本校验和不一致时，恢复已发布的 Diff SQL 并核对实际结构后再继续。

## 实现与验收

1. 实现集合目录扫描、SQL 解析与离线变更叠加。无数据库配置的验收覆盖两类 SQL 一致、缺少默认值或索引、漏删 DDL、表改名、跨表外键、无效的正向或反向语句、回滚结构错误、固定主键数据变更的逆操作配对，以及拒绝无法静态确认可逆的 DML。
2. 实现归属登记、每集合的历史和事务执行。真实数据库测试包括两个集合并行迁移、同一集合并发只执行一次、同表争抢时一方在执行前失败、回滚一个集合后其他集合的历史保持原版本。纳管测试覆盖只导出显式指定的表、结构漂移时拒绝登记、相同基线可安全重试和禁止回滚到基线之前。
3. 实现 CLI 和 Go 库入口，验收 `create`、`validate` 和 `schema` 在没有 PostgreSQL 的 Docker 构建阶段可运行，覆盖单集合路径、迁移根目录、混合目录和默认方言。项目集成测试用真实 PostgreSQL 对照内存结构推导，并验证历史 Diff 被修改、批量预检拒绝、批量执行中途失败后从各集合的 checkpoint 重试，以及提交响应丢失时的错误。
