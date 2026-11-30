# 迁移纪律与提交映射（issue #140 / 原 #96）

## 完全一致迁移证据

- **来源**：`friddle-self-recursive-agent/core_system_workservice`
- **迁移前 pin**：`9173403b1b3963b1fdc2faf742f5e606f6219068`（基线 `main`，issue-140 worktree 起点）
- **来源目录**：`connectors/deployhealth/`
- **迁移方式**：`cp -a` 逐文件复制，未改逻辑/接口/文案/测试；`MIGRATION.sha256` 为逐文件 sha256 证据（`sha256sum -c MIGRATION.sha256` 全 OK）。
- **新增文件**（非迁移代码，仅本仓自举面）：`README.md` / `service.yaml` / `MIGRATION.md` / `MIGRATION.sha256`。

## commit 映射表（可回退）

| 角色 | 仓 | commit |
|---|---|---|
| 迁移前（源码仍在主仓树内） | core_system_workservice | `9173403b1b3963b1fdc2faf742f5e606f6219068` |
| 迁移 commit（本仓 `main`，代码源） | build-deploy-system | 见本仓 HEAD（`git rev-parse HEAD`），亦记于主仓 `SUBMODULE_MIGRATION.md` |
| 主仓 submodule 化 commit | core_system_workservice | 见主仓 `agent/issue-140` 分支提交（本迁移作为其 pin） |

**回退**：主仓把 `.gitmodules` 中 `connectors/deployhealth` 条目与 gitlink 恢复到 `9173403…` 前的树即可（该树仍含完整源码）；本仓独立保留迁移 commit，不依赖主仓回退。

## 单一真相

迁移后本仓为 `connectors/deployhealth` 源码唯一可改处；主仓对应路径为 submodule（只 pin commit，不改源码）。漂移对账：`git -C <主仓> submodule status` 干净 + 本仓迁移文件 sha256 与 `MIGRATION.sha256` 一致。

## 已知后续项（迁移期不改代码，登记待办）

- 本仓无 `go.mod`（见 README 依赖形态）；若要独立 `go test`，需另立 replace 工程，不在本次迁移范围（不顺手重构）。
- `deployhealth` 的渠道绑定值（私域）仍属部署侧实例仓；本仓只承载 op 实现与契约，零部署锚点。
