# build-developer-system

**origin.role** = builtin developer-system 的构建/执行代码源（issue #140 / 原 #96 拆仓执行）。
**scope** = `builtin-developer-system`。
**ownerRefs** = `ServiceDesc/builtin-developer-system`（`core_design/systems/builtin/developer-system/desc.md`、`system.yaml`）、`ImplDoc/builtin-developer-system`（`core_system_instance/impl/developer-system.md`）。

## 本仓内容

本仓是从 `friddle-self-recursive-agent/core_system_workservice@9173403b1b3963b1fdc2faf742f5e606f6219068` 的 `connectors/dsh/` **逐字节迁移**出来的代码源：

| 文件 | 说明 |
|---|---|
| `dsh.go` | dsh builtin 命令执行连接器：白名单精确 argv 直 exec；白名单外 `ApprovalNeeded` 人审闸；先审计后执行（fail-closed） |
| `doc.go` | 包契约归属说明（default-dsh-agent/v1） |
| `h46_dsh_whitelist_audit_test.go` | 白名单/审计三例契约测试 |

逐文件 sha256 证据见 `MIGRATION.sha256`；迁移纪律与 commit 映射见 `MIGRATION.md`。

主仓 `connectors/dsh/` 现在是**指向本仓的 git submodule**（pin 本仓迁移 commit），主仓不再直接改这些源码。

## 依赖形态

本仓是 Go 源码镜像仓，**刻意不带 `go.mod`**：主仓通过 submodule 把本目录纳入同一 Go module（`github.com/friddle-self-recursive-agent/core_system_workservice/connectors/dsh`），`go build ./...` 才会把 dsh 包连同主仓一起编译并解析它对 `connectors`/`internal/opslog` 的引用。若本仓自带 `go.mod`，主仓 `./...` 会跳过嵌套模块，反而破坏编译——这是拆仓形态的约束，不是缺漏。

## service.yaml

`service.yaml` 按 `common_bussiness_system` 的 `SystemImport` 标准布局声明 `origin.repo` / `scope` / `domains`，并与 builtin Desc/Impl 对账。

## 宿主会话执行脚本补录（2026-11-30 主 agent，#140 验收补充）

auto-chain 首轮映射的是 connectors/dsh；developer-system 的**会话执行宿主**（dsh 桥拉起的单轮会话宿主命令）一直是部署侧未版本化孤儿文件，本提交首次入库，sha256 与部署侧逐一核对：

| 文件 | 部署侧 sha256（前 16） |
|---|---|
| service-session.sh | 4d072ba4ea6ac74b |
| service-session.mjs | 07e369ece44993b9 |
| task-spawn.sh | 62a89a5c1e59045a |
| ignite-loop.sh | c4199c4be0a724dd |

ownerRefs: core_design/systems/builtin/developer-system；部署侧 /home/friddle/bin 改为从本仓 pin 拉取（后续 follow-up：部署脚本指 submodule 路径）。
