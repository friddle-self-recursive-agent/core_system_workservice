# build-deploy-system

**origin.role** = builtin deploy-system 的健康探针 / 版本可见实现代码源（issue #140 / 原 #96 拆仓执行）。
**scope** = `builtin-deploy-system`。
**ownerRefs** = `ServiceDesc/builtin-deploy-system`（`core_design/systems/builtin/deploy-system/desc.md`、`system.yaml`）、`DeployDesign/builtin-deploy-system`（`deploy-design.md`）、`ImplDoc/builtin-deploy-system`（`core_system_instance/impl/deploy-system.md`，尤其 §7 一等 op 契约）。

## 本仓内容

本仓是从 `friddle-self-recursive-agent/core_system_workservice@9173403b1b3963b1fdc2faf742f5e606f6219068` 的 `connectors/deployhealth/` **逐字节迁移**出来的代码源：

| 文件 | 说明 |
|---|---|
| `deployhealth.go` | `deploy-healthprobe` OpsConnector：`healthprobe`（逐条 argv 判据 + 观测回传）/ `version`（版本回读）两个只读 op；argv 不经 shell、静态声明、超限/超时防护 |
| `deployhealth_test.go` | 六例契约测试（逐条留证 / 失败可见 / 临时目标拒绝 / 零声明显式缺口 / 非法 argv 装配期拒绝 / builtin 注册） |

逐文件 sha256 证据见 `MIGRATION.sha256`；迁移纪律与 commit 映射见 `MIGRATION.md`。

主仓 `connectors/deployhealth/` 现在是**指向本仓的 git submodule**（pin 本仓迁移 commit），主仓不再直接改这些源码。

## 依赖形态

本仓是 Go 源码镜像仓，**刻意不带 `go.mod`**：主仓通过 submodule 把本目录纳入同一 Go module（`github.com/friddle-self-recursive-agent/core_system_workservice/connectors/deployhealth`），`go build ./...` 才会连同主仓一起编译并解析它对 `connectors`/`internal/opslog` 等包的引用。自带 `go.mod` 会让主仓 `./...` 跳过嵌套模块，破坏编译——这是拆仓形态约束，不是缺漏。

## service.yaml

`service.yaml` 按 `common_bussiness_system` 的 `SystemImport` 标准布局声明 `origin.repo` / `scope` / `domains`，并与 builtin deploy-system 的 Desc / DeployDesign / Impl 对账。
