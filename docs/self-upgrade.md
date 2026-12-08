# self-upgrade —— cored 节点自动重启升级通路（#372，2026-12-09）

> 权威链：`core_system/systems/builtin/deploy-system/deploy-design.md` §rollout（healthGate/
> versionGate/回滚闸）→ 本文件（引擎派发面 + 最后一公里执行件的落地口径）。
> 声明纪律：本文件只描述本仓代码如何组织与判据词形；deploy 渠道/绑定值语义以 D 仓为准。

## 1. 背景（#360 close-on-merge 分型的产源半边补全）

#360 已把「运行时面修复合并 main」分型挂起（needs-deploy 转 deploy 待办），close 链
（`DeployEvidence360`→`VersionCoversFix`→回评【deploy-evidence】+close）与 deploy 事实事件
（GhDeployEvent，dedup=`gh-deploy:<kind>[:<commit>]`）都已就位。缺口只在产线侧：
「构建 → 换装 → READY → 版本实证」此前全部人工执行——本通路把这最后一公里自动化。

## 2. 通路总图

```
运行时面修复合并 origin/main（repo-push，merged=true）
  └─ ops 桥 aftermath（同拍，cmd/cored/ops_bridge.go）
       ├─ reportDeployEvent：GhDeployEvent 自产（#360 部署证据产源半边——既有）
       ├─ closeLandedAfterPush：needs-deploy 分型挂起项回评+打标（#360——既有）
       └─ maybeDispatchSelfUpgradeAfterPush：自升级派发（#372 触发面 A——本文件）
            └─ 独立进程 scripts/cored-self-upgrade.sh（setsid 派生，SELFUPGRADE_APPLY=1）
                 ① pull --ff-only → ② 版本对齐判定（aligned=noop）
                 → ③ go build -ldflags 注入 buildCommit（失败=显式缺口不部署）
                 → ④ 原子 mv 换装 + .bak 留档 → ⑤ start-cored.sh（#361 清锁/READY 闸复用）
                 → ⑥ 校验：`cored version` commit==目标 ∧ HTTP /v1/version shortCommit==目标
                    ∧ api 200（三判据）
                 → ⑦ 任一判据失败：自动回滚 .bak + 重启回滚版 + 非零退出（escalate 语义）

进程启动（cored 装配完成，cmd/cored/main.go）
  └─ bootSelfUpgrade372（#372 触发面 B——本文件，goroutine 非阻塞）
       ├─ 最近执行件结果 failed → Escalate 事件（R-ENG-15：升级失败绝不静默；
       │   回滚已由执行件完成，失败事实经事件+审计账双面可见）
       └─ 线上 bin commit 落后 origin/main HEAD（旧 bin=unknown=落后，#29 同词形）
            → 补派一次（missed/failed 升级跨重启自愈——GhDeployEvent 只在 repo-push 拍发，
              重启打断的升级走本面兜底）

close 链自动收口（既有，#360/#366）
  └─ 换装完成后 /v1/version buildCommit 越过修复 commit → judge 下一拍
     VersionCoversFix 命中 → 回评【deploy-evidence】+ issue 关闭（全程无人工）
```

## 3. 判据词形（单一权威，漂移即测试红）

| 词形 | 权威 | 引擎侧 | 执行件侧 |
|---|---|---|---|
| 运行时行为面判定 | `internal/approvaldiff/runtimeFaceDirs` | `deployKindForRunCommit`→`NeedsDeployByFiles` | — |
| 版本落后判定 | `parseBuildCommit`（cmd/cored/version.go） | `selfUpgradeBehind372`（unknown=落后） | `cored version` + timeout 5s 兜底 |
| commit 同一判定 | `sameCommit360`（≥7 位前缀） | 同词形内联 | `prefix_eq` 同词形 |
| 健康闸词形 | #361 `stale-lock-reaped`/`start-cored-not-ready` | — | `scripts/start-cored.sh` 全复用 |
| 单飞/冷却 | R-ENG-18 闸门幂等 | flock 探活 + `.last` 戳读面 | flock 持锁 + 戳写入 |
| 失败留痕 | R-ENG-15 静默失败禁止 | Escalate（dedup=`self-upgrade-failed:<ts>`） | 非 0 退出 + `.result` + 审计账 |
| run 留痕 | run 视图可见性红线 | history 行 `on=self-upgrade-dispatch` | — |

## 4. 鸡生蛋保险（issue 通路第 5 条）

升级 cored 自身的动作在**独立进程**执行（`SysProcAttr.Setpgid` 派生——cored 自我重启期间
执行件不随父死亡）；换装/重启由 `start-cored.sh` 拉起新 cored 接续；链状态经持久化跨重启
恢复——重启打断的升级由触发面 B（启动对账）补派，线上版本已对齐=noop 收敛。`#362` 的
nodeExecute boot 重派是 workflow 侧同族兜底，两者正交。

## 5. 频控（issue 通路第 6 条）

- **执行件**：flock 单飞（在途二拍直接退出）+ 冷却窗（`CORED_SELFUPGRADE_COOLDOWN`，缺省
  30m——任一终态都写 `.last` 戳，防抖不防收敛）。
- **派发面**：出发前 flock 探活（试锁即释——不与执行件争锁）+ 冷却戳读面——双层防抖，
  不叠锁不死锁。同一批次合并 N 个运行时面 commit 只派发一次（取最后一个 cored 面 commit
  为目标；执行件内部再对 `origin/main` HEAD 现算校准）。

## 6. 安全边界（零翻转纪律）

| 边界 | 声明 |
|---|---|
| 缺省关闭 | `CORE_SYSTEM_SELF_UPGRADE=on` 显式装配才动作；缺省 off=既有部署面零变化 |
| 默认 dry-run | 执行件缺省只留痕不动二进制；派发面注入 `SELFUPGRADE_APPLY=1` 才真实换装（部署语义显式，与 `selfupdate_core.sh` 同款纪律） |
| 出站零动作 | 执行件只做本机构建/换装/重启/校验/回滚；不做任何 git push/远端动作 |
| 回滚先行 | 校验三判据任一失败=自动回滚 `.bak` + 重启回滚版 + 非零退出；绝不把「没跑出结果」当成功（deploy-design §rollout failDecision 同源） |
| 路径参数化 | 全部路径 env 注入（缺省=部署面真值，与 `start-cored.sh` 同款）；测试经临时目录隔离，绝不碰在跑实例 |

## 7. 验收判据（机读）

1. **隔离桩**：`scripts/test-cored-self-upgrade.sh` 六测全绿（T1 aligned noop / T2 dry-run
   不动二进制 / T3 apply 全绿换装+双判据实证 / T4 探针失败自动回滚+非零退出 / T5 冷却窗 /
   T6 单飞）。
2. **引擎单测**：`go test ./cmd/cored/ -run Test372` 全绿（零翻转缺省 / repo/执行件缺席显式
   缺口词形 / 在途不堆单 / 冷却窗 skip / 派发成功+run 留痕行 / 触发面 A 只对运行时面派发 /
   behind 判定矩阵 / 启动对账落后补派+对齐零动作+失败 Escalate）。
3. **端到端（部署面）**：`SELFUPGRADE_APPLY=1` 一次真实升级——audit 账七步全 `ok`、
   `/v1/version` shortCommit==部署目标、api 200；needs-deploy 挂起项下一拍自动回评关闭。
