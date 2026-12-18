# cored-self-update

这是 cored 内置的定期判断与自动升级工作流（发行面 `builtin-optional`，出厂默认 `enabled: false`，由部署者按需开启）。

## 定位与触发

- 定时触发（`timer`）定期比对本机 cored 运行版本与远端发布基线（`origin/main` HEAD）。
- 判断节点复用 `NodeExecuteOps/global/core-development-judge`（`op: judge`，`params.kind: self-update`）。
- 判定词形（判定器 `judgeDeveloperLoop` 的 `kind: self-update` 分支）：
  - `upgrade` 表示已读取版本且需要升级，进入升级通道。
  - `current` 表示版本已对齐，直接进入 `Reporting`。
  - `close` 表示无法读取本机版本或远端基线，保留原因并从 `Analyzing` 进入 `Reporting`。
- 升级通路复用既有自升级执行件（`scripts/cored-self-upgrade.sh`，#372 七步账：构建→换装→READY→版本实证→失败回滚），凭据与地址只走声明面。

## 升级与回滚

- 判定 `upgrade` 后经确认闸进入 `deploy-system` 升级通道：拉取/构建 → 产物校验 → 替换部署重启 → `/v1/version` 与健康探针实证。
- 探针或版本核对失败时走 `rollback` 边回滚至上一可用二进制并留痕。
- 所有凭据与地址只走声明面 `Provider` / `secret:` 引用，禁止运行时直读环境变量。
