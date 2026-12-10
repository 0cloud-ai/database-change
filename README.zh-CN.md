# database-change

[English](README.md) · [版本下载](https://github.com/0cloud-ai/database-change/releases)

**面向表的 SQL 迁移工具，支持 PostgreSQL、MySQL 和 SQLite。** 每张表的完整目标结构放在 `ddl/`，每个版本的升级和回滚脚本放在 `changes/`。

## 怎么写一次迁移

假设 `0001` 已经创建了只有 `id` 的 `invoices` 表。现在要在 `0002` 加上 `status`，在 `billing` 迁移组中一起提交这三个文件。

**`ddl/invoices.sql`** 写改完后整张表的结构。

~~~sql
CREATE TABLE invoices (
    id integer PRIMARY KEY,
    status text NOT NULL DEFAULT 'pending'
);
~~~

**`changes/0002_add_status.up.sql`** 写升级时要执行的变更。

~~~sql
ALTER TABLE invoices ADD COLUMN status text NOT NULL DEFAULT 'pending';
~~~

**`changes/0002_add_status.down.sql`** 写回滚到上一个版本时要执行的变更。

~~~sql
ALTER TABLE invoices DROP COLUMN status;
~~~

原来的 `0001` 脚本保留，继续描述当初怎么建表。迁移组目录如下。 [浏览完整 SQLite 示例](examples/sqlite/migrations/billing)

~~~text
migrations/billing/
├── group.json
├── ddl/
│   └── invoices.sql
└── changes/
    ├── 0001_create_invoices.up.sql
    ├── 0001_create_invoices.down.sql
    ├── 0002_add_status.up.sql
    └── 0002_add_status.down.sql
~~~

`validate` 按版本顺序叠加 `up.sql`，将结果与 `ddl/` 对照，再检查每个 `down.sql` 是否恢复变更前的结构。校验无需连接数据库。比如升级脚本写的是默认值 `'pending'`，而 `ddl/invoices.sql` 写成了 `'draft'`，就会报出具体差异。

~~~text
changes and ddl disagree: table main.invoices column status differs at position 2
~~~

部署时，`up` 执行待应用的升级脚本，`down` 按版本倒序执行对应的回滚脚本。`ddl/` 用于展示和校验最终表结构。

## 安装

通过 Go 安装需要 Go 1.23 或更高版本。Release 也提供 Linux、macOS 和 Windows 的 AMD64、ARM64 安装包及 SHA-256 校验文件。 [下载 v0.0.1](https://github.com/0cloud-ai/database-change/releases/tag/v0.0.1) · [校验安装包](docs/guide.zh-CN.md#安装)

~~~sh
go install github.com/0cloud-ai/database-change/cmd/dbchange@v0.0.1
dbchange version
~~~

## 快速开始

在新检出的仓库中运行完整示例。它用 `group.json` 选择 SQLite，并开启只允许 DDL 的校验。

~~~sh
git clone https://github.com/0cloud-ai/database-change.git
cd database-change

group=./examples/sqlite/migrations/billing
dbchange --dir "$group" validate
export DATABASE_URL=./billing-demo.sqlite

dbchange --dir "$group" up --steps 1
dbchange --dir "$group" up
dbchange --dir "$group" status
dbchange --dir "$group" down --steps 1
dbchange --dir "$group" status
~~~

第一次 `up` 应用版本 `1` 并建表，第二次应用版本 `2`。此时 `status` 显示 checkpoint 为 `2`。回滚后，`status` 列被移除，原表保留，checkpoint 回到 `1`。

## 部署和接入

- 部署新镜像和回退旧镜像都可以用 `migrate`。它根据数据库 checkpoint 和镜像里的迁移文件判断方向。 [迁移到目标版本](docs/guide.zh-CN.md#迁移到目标版本)
- Docker 构建时运行 `validate`，部署时对目标数据库运行 `up`。多个应用共库时，每个迁移组仍有自己的 checkpoint。 [部署与 Docker CI](docs/guide.zh-CN.md#部署)
- 如果已有 CD 引擎执行数据库变更，可以用 `up --from 1 --emit-json` 离线导出 checkpoint 1 之后待执行的 SQL。 [为 CD 引擎导出 JSON](docs/guide.zh-CN.md#为-cd-引擎导出-json)
- 同一份迁移文件既可以给 CLI 使用，也可以通过 `embed.FS` 嵌入 Go 应用。 [Go 接入](docs/guide.zh-CN.md#go-接入)
- 可以把现有表纳管为基线，也可以使用历史中归档的 SQL 回退旧应用版本。 [纳管](docs/guide.zh-CN.md#纳管现有数据库) · [回滚](docs/guide.zh-CN.md#回滚)

## 架构

![CLI 和 Go API 共用同一个执行器，分别走离线校验与在线迁移路径](docs/images/architecture.zh-CN.svg)

CLI 和 Go API 共用迁移源、结构模型和执行器。PostgreSQL、MySQL、SQLite 驱动各自负责对应的锁和事务。 [架构设计](docs/design.md) · [命令参考](docs/guide.zh-CN.md#命令参考)

## 从源码构建

~~~sh
go build ./cmd/dbchange
go test ./...
go test -v ./test/scenarios/...
~~~

要运行 PostgreSQL 和 MySQL 在线场景，可以通过 `DBCHANGE_POSTGRES_TEST_URL` 和 `DBCHANGE_MYSQL_TEST_URL` 提供专用测试库。推送版本标签会触发发布，也可以本地运行 `bash scripts/build-release.sh v0.0.1` 打包。 [场景测试](test/scenarios/README.md) · [发布工作流](.github/workflows/release.yml) · [许可证](LICENSE)
