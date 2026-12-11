# dbchange 使用指南

[English](guide.md) · [首页](../README.zh-CN.md) · [架构设计](design.md)

## 安装

通过 Go 安装需要 Go 1.23 或更高版本。

~~~sh
go install github.com/0cloud-ai/database-change/cmd/dbchange@main
dbchange version
~~~

也可以下载对应系统与架构的安装包。将 `SHA256SUMS` 放在同一目录。下面以 Linux AMD64 为例，先校验文件，再解压运行。 [GitHub Release v0.0.1](https://github.com/0cloud-ai/database-change/releases/tag/v0.0.1)

~~~sh
archive=dbchange-v0.0.1-linux-amd64.tar.gz
grep -F "  $archive" SHA256SUMS | sha256sum -c -
tar -xzf "$archive"
./dbchange version
~~~

macOS 可将 `sha256sum -c -` 换成 `shasum -a 256 -c -`。Windows 可以用 `Get-FileHash -Algorithm SHA256` 计算哈希，与 `SHA256SUMS` 中对应项比较。解压后，将 `dbchange.exe` 所在目录加入 `PATH`。

## 迁移文件

一个目录对应一个**迁移组**。目录名就是组 ID，在同一个目标数据库内唯一。将每张表的完整定义放在 `ddl/`，将每个版本的成对脚本放在 `changes/`。不同迁移组可以使用同一个版本号。

~~~text
migrations/
  billing/
    group.json
    changes/
      0001_create_invoices.up.sql
      0001_create_invoices.down.sql
    ddl/
      invoices.sql
  accounts/
    changes/
      0001_create_accounts.up.sql
      0001_create_accounts.down.sql
    ddl/
      public.accounts.sql
~~~

- 脚本名采用 `<version>_<name>.up.sql` 和 `<version>_<name>.down.sql`。版本是按数值排序的正整数，允许跳号。`1` 和 `0001` 表示同一个版本。
- `ddl/` 下每个文件定义一张表，还可以包含该表的约束和索引。文件名采用 `<table>.sql` 或 `<schema>.<table>.sql`。PostgreSQL 默认使用 `public`，SQLite 使用 `main`，MySQL 使用连接选定的库。
- 调整表结构时，同时更新完整定义并添加两个方向的脚本。已发布脚本需要纠正时，用新版本修复。历史会检查已应用脚本的原始字节。

`group.json` 可选。`dialect` 支持 `postgres`、`mysql`、`sqlite`，默认是 `postgres`。开启 `disableDml` 后，升级、回滚和归档脚本都只接受受支持的 DDL。

~~~json
{
  "dialect": "mysql",
  "disableDml": true
}
~~~

首版覆盖常见的表、列、约束和索引变更。可逆 DML 使用字面量插入一行，回滚时按主键和整行数据精确匹配后删除。 [离线校验设计](design.md#离线结构校验)

## 命令参考

在命令前传入 `--dir`。包含 `changes/` 或 `ddl/` 的目录选中单个迁移组。根目录选中它下面一层的迁移组。目录本身有迁移文件又包含子迁移组时，工具会报目录结构错误。

~~~sh
dbchange --dir ./migrations/billing validate
dbchange --dir ./migrations validate
~~~

| 命令 | 数据库权限 | 支持根目录 | 行为 |
| --- | --- | --- | --- |
| `exec migrate [--to N]` | 读写 | 未指定 `--to` 时支持 | 到达目标版本，默认目标是本地最新版本 |
| `exec up [--steps N]` | 读写 | 是 | 应用待执行版本 |
| `exec down (--steps N \| --to N)` | 读写 | 否 | 回滚指定步数或到达目标版本 |
| `exec repair` | 读写 | 否 | 修复中断的 MySQL DDL 记录 |
| `exec adopt --version N` | 读写 | 否 | 登记经过校验的基线 |
| `plan migrate/up/down/repair/adopt` | 只读 | 与对应的 `exec` 相同 | 同样的参数，预览完整操作 |
| `status [--table NAME]` | 只读 | 是 | 查看组进度，或按表查询其所属组 |
| `init --table NAME [--table NAME ...] [--dialect D]` | 只读 | 否 | 读取表结构并生成本地基线文件 |
| `create [--version N] NAME` | 离线 | 否 | 生成配对 SQL 模板 |
| `validate` | 离线 | 是 | 校验升级、目标 DDL 和回滚 |
| `schema` | 离线 | 是 | 显示 `ddl/` 定义的目标结构 |

所有命令支持 `--json`。它只控制输出格式。

`dbchange version` 和 `dbchange help` 可以不传路径。退出码 `0` 表示成功，`2` 表示参数错误，`1` 表示校验或执行失败。对根目录使用支持 `--steps N` 的命令时，步数按组计算。

## 部署

在线命令通过 `DATABASE_URL` 连接数据库。为选中的迁移组提供匹配方言的地址。

| 方言 | `DATABASE_URL` 示例 |
| --- | --- |
| PostgreSQL | `postgres://user:password@db.example:5432/app?sslmode=require` |
| MySQL | `mysql://user:password@db.example:3306/app?tls=true`，也支持 Go MySQL 驱动 DSN |
| SQLite | `./billing.sqlite` 或 `sqlite:///srv/app/billing.sqlite` |

MySQL 使用 InnoDB，需要开启外键检查和严格 SQL 模式。DDL 和 DML 放到不同的迁移版本。Windows PowerShell 使用 `$env:DATABASE_URL = "…"` 设置环境变量。

在线命令对根目录批量执行时只连接一个数据库。各组分别部署到不同数据库时，分别传入连接地址。

~~~sh
DATABASE_URL="$ACCOUNTS_DATABASE_URL" dbchange --dir ./migrations/accounts exec up
DATABASE_URL="$BILLING_DATABASE_URL" dbchange --dir ./migrations/billing exec up
~~~

共库批量 `exec up` 会先预检所选迁移组，再按组 ID 顺序执行。中途失败时，已提交的进度会保留，运行 `status` 可查看重试位置。

### 迁移到目标版本

在 `main` 分支的源码目录执行 `go install ./cmd/dbchange`，安装带有 `exec migrate` 的版本。部署新镜像和回退旧镜像时，使用各自打包的迁移文件，执行同一条命令。

~~~sh
dbchange --dir ./migrations/billing exec migrate
~~~

默认目标是本地最新迁移版本。指定单组时，也可以通过 `--to N` 选择本地的某个版本。目标高于 checkpoint 就升级，低于就回滚，相同则无需执行迁移 SQL。旧镜像缺少较新的回滚脚本时，在线模式从数据库的迁移归档取回。历史校验和纳管基线限制仍然适用。已应用过迁移的组如果本地变更目录为空，回退到零必须显式指定 `--to 0`。

~~~sh
dbchange plan migrate --dir ./migrations/billing --to 2 --json
dbchange status --dir ./migrations --table public.invoices --json
~~~

在线指定迁移根目录时，每个组以各自的最新版本为目标。执行时先预检所有组，再逐组获取锁并重新规划。

### Docker CI

在构建阶段安装 `dbchange` 后复制迁移目录并执行校验。校验失败会使镜像构建失败。

~~~dockerfile
COPY migrations/ /app/migrations/
RUN dbchange --dir /app/migrations validate
~~~

校验只读取镜像中的文件。部署时另行运行 `exec up`，并传入目标 `DATABASE_URL`。

### 为 CD 引擎导出 JSON

`plan` 通过 `DATABASE_URL` 在只读事务里生成计划。选择 SQLite 时，数据库文件必须已经存在，可以是空文件。

~~~sh
dbchange plan migrate --dir ./migrations/billing --json > plan.json
dbchange plan down --dir ./migrations/billing --to 1 --json > rollback.json
~~~

计划包含 `format_version`、数据库方言、初始化批次 `bootstrap`，以及每个组的起止版本、当前历史 `history_before` 和按顺序执行的 `batches`。批次通过 `transactional` 标明是否开启事务。SQLite 的组内变更放在同一事务，PostgreSQL 按版本提交，MySQL DDL 在 journal 记录和写入历史的事务之间执行。

`operations` 包含业务 SQL、元数据写入和表归属检查。升级写入 `migration_history` 时会保存两个方向的脚本和校验和，回滚则删除被撤销版本的记录。按 `args` 绑定参数，`{"runtime":"utc_rfc3339"}` 在执行时取 UTC RFC 3339 时间。执行器应检查 `check_owner` 返回的表归属、`expected_affected_rows`、DML 的 `seed_guard` 和 SQLite 删表的 `drop_guard`。

计划对应读取时的数据库状态。外部执行器需要按方言取得锁，重新核对计划中的历史和 checkpoint，并保持批次的事务与失败恢复语义。生成计划失败时返回非零退出码，标准输出无计划。

## 纳管现有数据库

首次从现有库开始时，用 `init` 和重复的 `--table` 参数指定要纳管的表。工具只读取这些表的结构，生成完整表定义和成对的 `0001_baseline` 脚本。先审查文件并执行离线校验，再登记基线。`init` 和 `exec adopt` 使用指向现有数据库的 `DATABASE_URL`。

~~~sh
dbchange --dir ./migrations/billing init --dialect postgres \
  --table public.invoices \
  --table public.invoice_items

dbchange --dir ./migrations/billing validate
dbchange --dir ./migrations/billing exec adopt --version 1
dbchange --dir ./migrations/billing status
~~~

`exec adopt` 会对照实际结构和表归属，再记录版本 1。它只写迁移元数据，保留已有记录。基线是纳管后的回滚下限。空数据库使用 `exec up` 实际执行基线脚本。

## 回滚

手中有当前版本的迁移文件时，可以先按步数预览，再撤销最近一个版本。

~~~sh
dbchange --dir ./migrations/billing plan down --steps 1
dbchange --dir ./migrations/billing exec down --steps 1
~~~

回退旧镜像时，用旧镜像里的迁移文件和 `exec down --to` 指定目标 checkpoint。例如，数据库已经升到版本 3，旧镜像要求版本 2。

~~~sh
dbchange --dir ./migrations/billing exec down --to 2
~~~

工具核对本地可见的已应用历史，校验归档 SQL，再按版本降序回滚。`--to 0` 只适用于没有纳管基线的迁移组。回滚按脚本恢复结构和数据，要恢复的业务数据也需要脚本能够重建。

### MySQL DDL 中断

如果 MySQL DDL 失败或中断，历史中会留下 journal。使用对应版本的迁移文件查看状态并修复。

~~~sh
dbchange --dir ./migrations/billing status
dbchange --dir ./migrations/billing exec repair
dbchange --dir ./migrations/billing plan up
~~~

实际结构与变更前或变更后的状态明确匹配时，`exec repair` 会更新元数据。如果报告处在中间状态，先将实际结构恢复到其中一个确定状态，再运行修复。继续部署前可重新查看迁移计划。

## Go 接入

通过 `io/fs.FS` 使用和 CLI 相同的迁移文件。下面的例子嵌入快速开始中的 SQLite 迁移组。将 `examples/sqlite/migrations/` 复制到 Go 源文件旁，目录名保持为 `migrations/`。 [快速开始](../README.zh-CN.md#快速开始)

~~~go
package billing

import (
    "context"
    "embed"

    dbchange "github.com/0cloud-ai/database-change"
)

//go:embed migrations
var files embed.FS

const groupDir = "migrations/billing"

func Validate(ctx context.Context) error {
    runner, err := dbchange.New(files, nil, dbchange.Options{Dir: groupDir})
    if err != nil {
        return err
    }
    return runner.Validate(ctx)
}

func Migrate(ctx context.Context, dsn string) error {
    pool, err := dbchange.Open(dbchange.SQLite, dsn)
    if err != nil {
        return err
    }
    defer pool.Close()

    runner, err := dbchange.New(files, pool, dbchange.Options{Dir: groupDir})
    if err != nil {
        return err
    }
    return runner.Up(ctx, 0)
}
~~~

连接池由应用管理，也可以传入已有的同方言 `*sql.DB`。传 `nil` 可以离线调用 `Validate` 和 `Schema`。需要读取或执行迁移时，使用有连接池的 `Status`、`Plan`、`Up`、`Down`、`DownTo` 或 `Adopt`。`Up(ctx, 0)` 会执行全部待应用版本。 [Go API 参考](https://pkg.go.dev/github.com/0cloud-ai/database-change@v0.0.1)
