# dbchange 使用指南

[English](guide.md) · [首页](../README.zh-CN.md) · [架构设计](design.md)

## 安装

通过 Go 安装需要 Go 1.23 或更高版本。

~~~sh
go install github.com/0cloud-ai/database-change/cmd/dbchange@v0.0.1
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

| `dbchange --dir PATH` 后的命令 | 数据库访问 | 迁移根目录 | 行为 |
| --- | --- | --- | --- |
| `create [--version N] NAME` | 离线 | 单组 | 在 `changes/` 生成一对模板 |
| `validate` | 离线 | 支持 | 叠加变更，对照最终 DDL 并逐版检查回滚 |
| `schema [--json]` | 离线 | 支持 | 展示 `ddl/` 中的目标结构 |
| `status [--json]` | 只读 | 支持 | 查看 checkpoint、待执行版本和历史冲突 |
| `plan up [--steps N] [--json]` | 只读 | 支持 | 预览升级 |
| `plan down --steps N [--json]` | 只读 | 支持 | 按步数预览回滚 |
| `init --table NAME [--table NAME ...] [--dialect D]` | 只读 | 单组 | 导出表定义和基线脚本 |
| `adopt --version N` | 写入元数据 | 单组 | 登记已核对的基线 |
| `migrate [--to N]` | 读写 | 未指定 `--to` 时支持 | 自动升级或回滚到目标版本 |
| `migrate [--to N] --emit-json [--from N]` | 只读，指定 `--from` 后离线 | 在线且未指定 `--to` 时支持 | 导出迁移到目标版本所需的 SQL |
| `up [--steps N]` | 读写 | 支持 | 执行待应用迁移 |
| `down --steps N` 或 `down --to N` | 读写 | 单组 | 撤销最近版本，或用归档脚本回到目标版本 |
| `up [--steps N] --emit-json [--from N]` | 只读，指定 `--from` 后离线 | 在线时支持 | 按执行顺序导出升级 SQL |
| `down (--steps N \| --to N) --emit-json [--from N]` | 只读，指定 `--from` 后离线 | 单组 | 按执行顺序导出回滚 SQL |
| `repair` | 写入元数据 | 单组 | 核对并恢复中断的 MySQL DDL 记录 |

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
DATABASE_URL="$ACCOUNTS_DATABASE_URL" dbchange --dir ./migrations/accounts up
DATABASE_URL="$BILLING_DATABASE_URL" dbchange --dir ./migrations/billing up
~~~

共库批量 `up` 会先预检所选迁移组，再按组 ID 顺序执行。中途失败时，已提交的进度会保留，运行 `status` 可查看重试位置。

### 迁移到目标版本

在 `main` 分支的源码目录执行 `go install ./cmd/dbchange`，安装带有 `migrate` 的版本。部署新镜像和回退旧镜像时，使用各自打包的迁移文件，执行同一条命令。

~~~sh
dbchange --dir ./migrations/billing migrate
~~~

默认目标是本地最新迁移版本。指定单组时，也可以通过 `--to N` 选择本地的某个版本。目标高于 checkpoint 就升级，低于就回滚，相同则无需执行迁移 SQL。旧镜像缺少较新的回滚脚本时，在线模式从数据库的迁移归档取回。历史校验和纳管基线限制仍然适用。已应用过迁移的组如果本地变更目录为空，回退到零必须显式指定 `--to 0`。

~~~sh
dbchange --dir ./migrations/billing migrate --to 2 --emit-json
dbchange --dir ./migrations/billing migrate --from 1 --emit-json > plan.json
~~~

`--emit-json` 只导出计划，`direction` 为 `up`、`down` 或 `none`。指定 `--from` 时可离线导出，本地文件需要覆盖到这个 checkpoint。在线指定根目录时，每个组以各自的最新版本为目标。导出返回计划数组，直接执行则先预检所有组，再依次执行。

### Docker CI

在构建阶段安装 `dbchange` 后复制迁移目录并执行校验。校验失败会使镜像构建失败。

~~~dockerfile
COPY migrations/ /app/migrations/
RUN dbchange --dir /app/migrations validate
~~~

校验只读取镜像中的文件。部署时另行运行 `up`，并传入目标 `DATABASE_URL`。

### 为 CD 引擎导出 JSON

如果部署系统负责执行 SQL 和维护迁移记录，可以用 `--emit-json` 生成本次的执行计划。对单个组传入 `--from`，使用 CD 引擎记录的当前 checkpoint。该模式校验本地迁移文件，忽略 `DATABASE_URL`。从未应用过迁移的组使用 `--from 0`。

~~~sh
dbchange --dir ./examples/sqlite/migrations/billing up --from 1 --emit-json > plan.json
dbchange --dir ./examples/sqlite/migrations/billing down --from 2 --to 1 --emit-json > rollback.json
~~~

第一条命令会输出以下升级计划。

~~~json
{
  "format_version": 1,
  "group": "billing",
  "dialect": "sqlite",
  "direction": "up",
  "from_version": 1,
  "to_version": 2,
  "migrations": [
    {
      "version": 2,
      "name": "add_status",
      "file": "billing/changes/0002_add_status.up.sql",
      "sha256": "c4d485f9d38457c69a5b9ee3539e42430a9dad4c4d046b092acf126723c362e5",
      "sql": "ALTER TABLE invoices ADD COLUMN status text NOT NULL DEFAULT 'pending';\n",
      "statements": [
        {"sql": "ALTER TABLE invoices ADD COLUMN status text NOT NULL DEFAULT 'pending'"}
      ]
    }
  ]
}
~~~

每个迁移的 `sql` 保留 UTF-8 原始脚本，`sha256` 对应脚本原始字节。CD 引擎可以按自身接口使用完整脚本，或逐条执行 `statements`。受支持的可逆 DML 会通过 `expected_affected_rows` 标注预期影响一行。升级按版本升序，回滚按版本降序。没有待执行项时，起止版本相同，`migrations` 为 `[]`。计划生成失败时，命令返回非零退出码，标准输出无 JSON。

省略 `--from` 时，命令通过 `DATABASE_URL` 从 dbchange 历史读取组 checkpoint。在线用根目录执行 `up --emit-json` 会返回多个组计划组成的数组。在线执行 `down --to` 时，可以从 dbchange 历史归档读取更新版本的回滚脚本。离线回滚需要本地迁移文件覆盖到 `--from` 指定的版本。CD 引擎自己维护迁移历史时，需要保留这份迁移文件用于回滚。

导出过程不执行迁移 SQL，也不写入 dbchange 历史。CD 引擎应在执行前确认 `from_version` 仍是当前 checkpoint，负责并发控制、数据库运行时检查、事务和失败恢复，并在执行成功后推进自己的 checkpoint。

## 纳管现有数据库

首次从现有库开始时，用 `init` 和重复的 `--table` 参数指定要纳管的表。工具只读取这些表的结构，生成完整表定义和成对的 `0001_baseline` 脚本。先审查文件并执行离线校验，再登记基线。`init` 和 `adopt` 使用指向现有数据库的 `DATABASE_URL`。

~~~sh
dbchange --dir ./migrations/billing init --dialect postgres \
  --table public.invoices \
  --table public.invoice_items

dbchange --dir ./migrations/billing validate
dbchange --dir ./migrations/billing adopt --version 1
dbchange --dir ./migrations/billing status
~~~

`adopt` 会对照实际结构和表归属，再记录版本 1。它只写迁移元数据，保留已有记录。基线是纳管后的回滚下限。空数据库使用 `up` 实际执行基线脚本。

## 回滚

手中有当前版本的迁移文件时，可以先按步数预览，再撤销最近一个版本。

~~~sh
dbchange --dir ./migrations/billing plan down --steps 1
dbchange --dir ./migrations/billing down --steps 1
~~~

回退旧镜像时，用旧镜像里的迁移文件和 `down --to` 指定目标 checkpoint。例如，数据库已经升到版本 3，旧镜像要求版本 2。

~~~sh
dbchange --dir ./migrations/billing down --to 2
~~~

工具核对本地可见的已应用历史，校验归档 SQL，再按版本降序回滚。`--to 0` 只适用于没有纳管基线的迁移组。回滚按脚本恢复结构和数据，要恢复的业务数据也需要脚本能够重建。

### MySQL DDL 中断

如果 MySQL DDL 失败或中断，历史中会留下 journal。使用对应版本的迁移文件查看状态并修复。

~~~sh
dbchange --dir ./migrations/billing status
dbchange --dir ./migrations/billing repair
dbchange --dir ./migrations/billing plan up
~~~

实际结构与变更前或变更后的状态明确匹配时，`repair` 会更新元数据。如果报告处在中间状态，先将实际结构恢复到其中一个确定状态，再运行修复。继续部署前可重新查看迁移计划。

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
