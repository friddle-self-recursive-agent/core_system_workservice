# Submodule 迁移台账（issue #140 / 原 #96 纠偏重开）

> 按 #96 原方案执行：先代码完全一致迁移（逐文件 sha256 证据），再把主仓对应目录换成 git submodule（pin 迁移 commit），独立仓为代码源、主仓禁改源码。

## 迁移前 → 迁移后 commit 映射表（可回退）

| 主仓目录（迁移前） | 独立仓（迁移后代码源） | 迁移前 pin（主仓） | 迁移 commit（独立仓 main，submodule pin） |
|---|---|---|---|
| `connectors/dsh/` | `build-developer-system` | `9173403b1b3963b1fdc2faf742f5e606f6219068` | `2a7e173c917104458b01d5b4b11e5a9aa1220e92` |
| `connectors/deployhealth/` | `build-deploy-system` | `9173403b1b3963b1fdc2faf742f5e606f6219068` | `e3a937ce2e065a4c4b7d6825e625334ffd9d9022` |
| `deploy/` | `builtin-deploy-service` | `9173403b1b3963b1fdc2faf742f5e606f6219068` | `ee4a704cee5f36ec7b4597ed778362e2500b6b13` |

## .gitmodules 三条

| path | url |
|---|---|
| `connectors/dsh` | `git@github.com:friddle-self-recursive-agent/build-developer-system.git` |
| `connectors/deployhealth` | `git@github.com:friddle-self-recursive-agent/build-deploy-system.git` |
| `deploy` | `git@github.com:friddle-self-recursive-agent/builtin-deploy-service.git` |

## 迁移一致性证据

每个独立仓根目录带 `MIGRATION.sha256`（迁移前同源文件逐文件 sha256）+ `MIGRATION.md`（纪律/映射/后续项），`sha256sum -c MIGRATION.sha256` 全 OK。主仓 submodule init 后可在对应路径复核同一命令；`git submodule status` 三 pin 前缀为空格（干净，无 `+`/`-`）。

## 回退

任一边出问题：把主仓 `.gitmodules` 对应条目与 gitlink 恢复到迁移前 pin `9173403…` 的树（该树仍含三目录完整源码，可直接 `git checkout 9173403 -- <path>`），独立仓迁移 commit 独立保留、不受回退影响。

## 单一真相 / 漂移对账

- 源码只改独立仓；主仓对应路径为 submodule，禁直接改其中文件。
- 对账命令：`git submodule status` + 各仓 `sha256sum -c MIGRATION.sha256`；两者干净即无漂移。
- CI/build：`git submodule update --init --recursive` 后 `go build ./... && go vet ./... && CORE_SYSTEM_SCHEME=<本机>/core_design/core/scheme.yaml go test ./...`（scheme 路径 env 覆盖是测试既有契约，非本迁移引入；不带则 internal/scheme、internal/scheduler 吃 Mac 缺省绝对路径而失败）。
- 迁移期不顺手重构：脚本路径约定、无 go.mod 等已知边界登记在各独立仓 `MIGRATION.md`，留给后续 issue。
