# database-change 设计文档

本文是 v0.1 的实现草案。项目用 Go 编写，为应用提供可版本化的 SQL 数据库迁移。开发者在 Git 中维护迁移文件，部署流程通过 CLI 应用迁移，Go 应用也可以调用同一套执行逻辑。

## 首版范围

- 支持 PostgreSQL 16–18，CLI 从本地目录读取迁移，Go 库接受 `io/fs.FS`，可直接使用 `embed.FS`。
- 支持创建、校验、预览、执行和回滚迁移，并记录每个已应用版本及其 SQL 校验和。
- 首版只支持可在 PostgreSQL 事务中执行的 SQL。MySQL、SQLite、远程迁移源、非事务迁移和现有数据库的基线导入留待后续版本。
- 文件沿用 `golang-migrate` 常见的 `.up.sql` 和 `.down.sql` 命名，便于复用已编写的 SQL。首次接入已有数据库时，需要另行核对实际结构和已执行版本。首版的历史表独立管理。 [golang-migrate](https://github.com/golang-migrate/migrate)

## 迁移文件

~~~text
migrations/
  20261209090000_create_users.up.sql
  20261209090000_create_users.down.sql
  20261209093000_add_users_email_index.up.sql
  20261209093000_add_users_email_index.down.sql
~~~

文件名形如 `<version>_<name>.<direction>.sql`。版本是可存入 PostgreSQL `BIGINT` 的正整数，按数值排序，允许跳号。解析后数值相同的版本视为同一版本，因此 `01` 与 `1` 不能分别定义两次迁移。名称用小写字母开头，可包含小写字母、数字和下划线。同一版本必须有同名的 `up` 和 `down` 两个文件。

迁移源扫描单层目录，忽略子目录和普通说明文件。格式错误的 SQL 文件名、重复版本或方向、缺失配对、空脚本和无法读取的文件会使校验失败。执行前读取所需文件的原始字节，计算 SHA-256，并使用同一份字节执行，避免校验后文件变更。

`create` 默认使用 UTC 时间和秒级精度生成版本，也接受 `--version`。同一目录的创建操作通过文件锁串行执行，持锁后扫描现有版本。新版本必须大于当前最大版本，两个文件均使用独占创建，冲突直接报错。普通创建失败时仅清理本次已创建的文件。进程中断留下的半对文件由 `validate` 报出。生成模板后，需要填入正向和回滚 SQL 才能通过校验。

## CLI

数据库命令从 `DATABASE_URL` 读取连接串，CI 可通过密钥环境变量注入。默认迁移目录为 `./migrations`，可用全局参数 `--dir` 覆盖。

| 命令 | 行为 |
| --- | --- |
| `dbchange create add_users_email_index` | 生成一对 SQL 模板 |
| `dbchange validate` | 离线校验文件命名、配对和 SQL，供 CI 使用 |
| `dbchange status [--json]` | 显示已应用、待应用及校验不一致的版本 |
| `dbchange plan up [--steps N] [--json]` | 显示将应用的版本顺序 |
| `dbchange up [--steps N]` | 正序应用全部或最多 N 个待应用版本，已是最新时成功退出 |
| `dbchange plan down --steps N [--json]` | 显示将回滚的版本顺序 |
| `dbchange down --steps N` | 倒序回滚指定数量的已应用版本 |

显式传入的步数必须是正整数。若回滚步数超过已应用数量，整个请求在执行 SQL 前失败。`status` 和 `plan` 通过只读事务查看同一数据库快照，历史表不存在时视为尚未应用迁移。执行命令持锁后重新读取历史并生成计划。

成功返回退出码 `0`，参数错误返回 `2`，校验、状态冲突或数据库执行错误返回 `1`。错误包含能定位问题的版本、方向、文件名和数据库 SQLSTATE（如有）。默认日志省略连接串、完整 SQL 和可能包含数据的数据库错误详情。

## 历史与计划

首版用固定表 `public.database_change_migrations` 存储当前已应用的版本。首次执行由迁移连接在持锁后初始化历史表。迁移账号需要读取和写入历史表，以及执行迁移 SQL 的数据库权限。只有在工具负责建表时才需要在 `public` 中创建该表的权限。

| 列 | 含义 |
| --- | --- |
| `version BIGINT PRIMARY KEY` | 迁移版本 |
| `name TEXT NOT NULL` | 第一次应用时的迁移名称 |
| `up_sha256 TEXT NOT NULL` | 正向文件的 SHA-256 十六进制值 |
| `down_sha256 TEXT NOT NULL` | 回滚文件的 SHA-256 十六进制值 |
| `applied_at TIMESTAMPTZ NOT NULL` | 本次应用时间，由数据库记录 |

已应用版本必须与源目录中按版本排序后的前缀完全匹配。历史版本被删除或改名、任一方向的校验和改变、在已应用版本之间补插旧版本，都会阻止后续执行。`status` 报告具体差异。`up` 从前缀末尾往后取待应用版本，`down` 从前缀末尾倒序取版本。回滚成功后删除对应行，后续 `up` 可以重新应用。已发布的迁移文件应保留在版本库中，新的结构调整用新版本表达。

## 执行、并发与恢复

1. 校验迁移源和参数，向连接池借用一条专用 PostgreSQL 连接。
2. 在这条连接上获取数据库范围内的会话级 advisory lock。锁键取字符串 `database-change:public.database_change_migrations` 的 SHA-256 前 8 字节，按大端解释为有符号 64 位整数，同一数据库的执行实例争用同一把锁。默认最多等 30 秒，以可取消的方式尝试获取。锁超时报错并退出。整个批次在同一会话上持锁，包括初始化、读取历史和执行。 [PostgreSQL advisory locks](https://www.postgresql.org/docs/current/explicit-locking.html#ADVISORY-LOCKS)
3. 逐个迁移开启事务并执行脚本。`up` 在同一事务中插入历史行，`down` 在同一事务中删除历史行。SQL 或历史写入失败时回滚当前事务并停止，之前已经提交的迁移保留。连接应直连 PostgreSQL，或经过能维持同一后端会话的代理。
4. 正常结束、报错或取消后均尝试回滚未结束的事务并释放锁。清理使用独立的限时上下文。若无法确认解锁，就从连接池移除并关闭该连接，避免下次借用时仍持锁。

脚本可包含多条语句，驱动把原始 SQL 交给 PostgreSQL 执行。校验使用能识别 PostgreSQL 语法的解析器检查顶层语句，覆盖注释、字符串中的分号和 dollar-quoted 函数体。校验拒绝顶层事务控制语句。编写脚本时，应避免修改迁移历史、操作 advisory lock 或留下持久的会话设置，这些要求由代码审查确认。事务内不支持的语句（如 `CREATE INDEX CONCURRENTLY`）由 PostgreSQL 拒绝。迁移脚本由项目维护者审阅，事务只覆盖数据库能够回滚的操作。

进程中断后，用 `status` 检查实际已提交的版本，再按需重跑。若连接在 `COMMIT` 时断开，命令应明确报告提交结果未知，停止批次并提示先重新读取历史。执行器不自动重试该版本。人为变更导致校验不一致时，先恢复已发布的文件并核对数据库，再继续迁移。首版不提供改写历史版本的命令。

## Go 接口与代码组织

根包 `dbchange` 提供 `New(source fs.FS, pool *pgxpool.Pool, opts Options) (*Runner, error)`。连接池生命周期由调用方管理。下列方法与 CLI 使用同一套校验、计划和执行逻辑，连接、等待和执行过程均接受 `context.Context`。

~~~go
func (r *Runner) Validate(ctx context.Context) error
func (r *Runner) Status(ctx context.Context) (Status, error)
func (r *Runner) Plan(ctx context.Context, direction Direction, steps int) (Plan, error)
func (r *Runner) Up(ctx context.Context, steps int) error
func (r *Runner) Down(ctx context.Context, steps int) error
~~~

Go 接口中，正向的 `steps == 0` 表示应用全部待执行版本，回滚需要正数。执行错误应允许调用方区分文件校验失败、历史不一致、锁超时和提交结果未知。CLI 负责解析参数、处理进程信号和输出结果。首版采用 `pgx/v5`，数据库适配层先作为内部包实现。

~~~text
cmd/dbchange/        CLI
internal/source/    文件扫描、配对、SQL 校验和校验和计算
internal/postgres/  会话锁、历史表与事务执行
runner.go           Go API、迁移计划与执行编排
docs/design.md      本文
~~~

## 实现与验收

1. 实现版本解析、文件配对、SQL 校验、`create` 和 `validate`。单测覆盖同版本不同数字写法、生成冲突、缺少配对、脚本事务控制和函数体内的分号。
2. 实现 PostgreSQL 历史表、锁和事务执行。真实数据库集成测试覆盖正向应用、重复执行、回滚后重新应用、哈希变化、补插旧版本、批次中途失败及提交响应丢失。重点验证结构与历史记录一同提交或回滚。
3. 接入 CLI 和 `embed.FS`，验证两个进程同时执行时每个版本只应用一次，一方被取消后另一方可以继续，以及 `plan` 和 `status` 不创建历史表。发布 v0.1 时提供 Go 安装命令和端到端示例。
