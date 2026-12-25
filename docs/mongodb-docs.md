# MongoDB 文档库

启动 cored 时用 `--docs-backend mongodb` 选择 MongoDB。默认后端仍为 SQLite。MongoDB 只接管文档库，运行态、审计、Secret 和媒体文件沿用各自的配置。部署时保持原有 `--ops-db`、`--runtime-store`、`--secrets-db` 和 `--media-root`。

## 连接和权限

配置可写的 MongoDB 副本集。cored 使用事务同时写入现行正文和历史。单成员副本集可以运行事务，节点故障会导致服务不可用。生产环境需要单独规划备份和恢复。

| 环境变量 | 内容 |
| --- | --- |
| `CORE_SYSTEM_MONGODB_URI` | 无凭据的副本集连接地址，示例为 `mongodb://mongo.example.invalid:27017/?replicaSet=rs0` |
| `CORE_SYSTEM_MONGODB_DATABASE` | 文档库名，默认 `docs`。同一个库也是认证库 |
| `CORE_SYSTEM_MONGODB_USER` | 目标库的应用用户，授权范围为该库的 `readWrite` |
| `CORE_SYSTEM_MONGODB_PASSWORD` | 经部署秘密注入，和用户一起配置 |

不要把凭据写进地址、命令参数或仓库。MongoDB 模式忽略 `--docs-db`。给出 `--docs` 时仅在现行集合为空时尝试导入旧布局，迁移已有库前不要用空目标启动 cored。手动执行文档同步时用 `cored documents sync --docs-backend mongodb` 选择同一个库。两个数据库都配置时必须显式指定同步后端。

## 从 MariaDB 复制

在可访问两个数据库的受控环境构建 `go build -o docs-migrate ./cmd/docs-migrate`。通过部署环境注入来源 `CORE_SYSTEM_DB_DSN` 和上表中的目标配置。工具固定读取 MariaDB 的 `docs` 库，使用只读、可重复读事务。来源需要全部八张 InnoDB 表。

| 命令 | 行为 |
| --- | --- |
| `./docs-migrate` | 仅读取来源，检查字段、编码和行数 |
| `./docs-migrate --apply` | 只接受全新空库，建立索引，复制并逐行核验。拒绝覆盖已有集合 |
| `./docs-migrate --verify` | 重新获取源快照，逐行比对目标，只读。源发生变化也会报差异 |

工具原样复制 `doc`、`doc_history`、`builtin_revision`、`doc_media_review`、`session_config`、`session_writeback`、`work_context_records` 和 `work_context_views`。保留 SQL 主键、历史版本、时间字符串、原始正文与回写字段。每行按固定列顺序以 BSON 编码并计算 SHA-256，比较全部字段，包括空集合和新增行。MongoDB 内部的 `_id` 不参与对比。额外的 `docs_state` 保存历史与回写序列及迁移状态。失败后 `copying` 状态禁止 cored 挂载该目标，排除原因后换空库重试。工具不删源数据、不持续同步、不切换服务。

## 正式切换与回退

1. 先完成预迁移。检查可恢复的源库备份，确认媒体和秘密库备份齐全。核对实际部署的 cored 镜像已包含 MongoDB 支持。
2. 在维护窗口确认无在途任务，停止所有文档写入方，包括 cored 后台写入和外部同步工具。执行 `--verify`。若有差异，使用另一个已授权的空目标库重新 `--apply` 和 `--verify`，保留预迁移库。
3. 核验通过后，仅修改文档后端和目标配置。先限制业务流量，启动 cored，核对根 Scheme、对象列表、版本历史、正文检索、媒体审核、会话配置和工作上下文。用隔离的测试对象检查写入、冲突与回读，再恢复业务流量。
4. 若 MongoDB 未产生新写入，可以恢复原有 MariaDB 配置。若已经发生写入，先停止写入并备份两端，核对及补齐差异后再回退，避免丢失新版本。

## 测试

用隔离的本地副本集设置 `CORE_TEST_MONGO_URI`，运行 `go test ./cmd/docs-migrate ./cmd/cored ./internal/repository ./internal/workcontext`。集成用例自行创建和清理带随机时间后缀的测试库。不要把测试变量指向生产服务。
