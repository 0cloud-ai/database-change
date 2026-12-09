# database-change

[English](README.md) · [版本下载](https://github.com/0cloud-ai/database-change/releases)

**面向表的 SQL 迁移工具，支持 PostgreSQL、MySQL 和 SQLite。**

可以在部署任务中调用 `dbchange` CLI，也可以把同一套迁移嵌入 Go 应用。多个应用共用数据库时，每个应用仍可维护独立的迁移组。每张表的完整定义和逐版变更放在一起，代码审查时既能看到这次改了什么，也能看到改完之后的表结构。

![dbchange 架构图，展示 CLI 与 Go API 如何共用迁移执行器，以及离线校验和连接数据库后的执行流程](docs/images/architecture.zh-CN.svg)

## 功能

- **部署前离线校验。** 在内存中叠加变更，对照 `ddl/` 并验证逆向脚本，可以在 CI 中运行。
- **按组独立部署。** 每个迁移组有自己的 checkpoint 和表归属，可以共库，也可以各自连接不同的数据库。
- **纳管现有表。** 导出指定表的结构，核对基线后再继续执行新迁移。
- **用旧镜像回滚。** 指定目标版本后，从数据库历史中读取原始回滚脚本。

## 安装

Release 提供 Linux、macOS 和 Windows 的 AMD64、ARM64 安装包。通过 Go 安装需要 Go 1.23 或更高版本，构建无需 CGO。 [下载 v0.0.1](https://github.com/0cloud-ai/database-change/releases/tag/v0.0.1) · [安装包校验](docs/guide.zh-CN.md#安装)

~~~sh
go install github.com/0cloud-ai/database-change/cmd/dbchange@v0.0.1
dbchange version
~~~

## 快速开始

在一个空的工作目录中运行以下命令。示例创建 SQLite 迁移组，完成离线校验、升级和回滚。

~~~sh
mkdir -p migrations/billing/changes migrations/billing/ddl
printf '{"dialect":"sqlite"}\n' > migrations/billing/group.json

cat > migrations/billing/ddl/invoices.sql <<'SQL'
CREATE TABLE invoices (
    id integer PRIMARY KEY,
    status text NOT NULL DEFAULT 'pending'
);
SQL

cp migrations/billing/ddl/invoices.sql migrations/billing/changes/0001_create_invoices.up.sql
printf 'DROP TABLE invoices;\n' > migrations/billing/changes/0001_create_invoices.down.sql

dbchange --dir ./migrations validate
export DATABASE_URL=./billing.sqlite
dbchange --dir ./migrations/billing plan up
dbchange --dir ./migrations/billing up
dbchange --dir ./migrations/billing status
dbchange --dir ./migrations/billing down --steps 1
~~~

升级后，`status` 会显示 checkpoint 为 `1`。回滚会删除示例表。之后每次调整结构，都应提交成对的 `.up.sql` 和 `.down.sql`，并更新对应的完整表定义。

## 文档

| 入口 | 内容 |
| --- | --- |
| [CLI 与迁移文件](docs/guide.zh-CN.md#命令参考) | 命令、`--dir` 用法和迁移组目录结构 |
| [部署与 Docker CI](docs/guide.zh-CN.md#部署) | 连接地址、构建时离线校验和多个数据库的部署方式 |
| [纳管与回滚](docs/guide.zh-CN.md#纳管现有数据库) | 已有表、旧镜像回退和 MySQL 中断恢复 |
| [Go 接入](docs/guide.zh-CN.md#go-接入) | `embed.FS`、离线校验和执行迁移 |
| [架构与设计](docs/design.md) | 结构模型、元数据、锁和事务边界 |

## 从源码构建

~~~sh
go build ./cmd/dbchange
go test ./...
go test -v ./test/scenarios/...
~~~

如果要运行 PostgreSQL 和 MySQL 的在线场景，可通过 `DBCHANGE_POSTGRES_TEST_URL` 和 `DBCHANGE_MYSQL_TEST_URL` 提供专用的测试库。推送版本标签会触发测试、打包和发布。 [场景测试](test/scenarios/README.md) · [发布工作流](.github/workflows/release.yml) · [许可证](LICENSE)

本地构建发布包可运行 `bash scripts/build-release.sh v0.0.1`。已有标签可在 Release 工作流中手动重跑。
