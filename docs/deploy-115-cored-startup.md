# cored 换装 SOP（v2，2026-12-09 起「换装三步」收成「一步」）

> 适用机：部署机（部署身份自定）。历史版本（手工三步）见下文附录。
> 本页为开源声明面（R-PUB-1）：路径/端口/账号一律占位符，部署真值记部署侧
> friddle_decision.md（R-PUB-2），不入公开仓。

## 0. 占位符对照（R-PUB-1）

| 占位符 | 含义 | 真值记处（部署侧） |
|---|---|---|
| `<部署根目录>` | self-recursive-agent 仓架根 | friddle_decision.md |
| `<工具根目录>` | start-cored/cored 二进制所在 bin 目录 | 同上 |
| `<node 根目录>` | node v24 所在 nvm 目录 | 同上 |
| `<状态目录>` | start-cored 日志等运行态目录 | 同上 |
| `<插件仓 dist>` | dsh 宿主服务的 console dist 目录 | 同上 |

## 1. 一句话 SOP

```bash
bash <工具根目录>/start-cored.sh   # 或 scripts/start-cored.sh
```

换装（升级 cored 二进制）之后**只需要跑启动脚本**：start-cored.sh 内置 **#434 换装
dist 对齐闸**——启动前自检 `cored version.commit` 与部署面 `web/dist version.json.commit`，
不一致即自动完成「重建 → 同步 → 重启宿主」三步并回读自证；三步任一失败**红字提醒并退出
非零**，绝不静默带着旧 dist 上线。

## 2. 对齐闸行为（#434）

| 现场判定 | 动作 |
|---|---|
| `cored commit == dist commit` | 绿字 `dist-align: ok`，直接启动（零重建） |
| 不一致 | 自动：① `web npm run build`（node/npm 走 nvm 固定路径）→ ② `rsync -a --delay-updates web/dist/ → 插件仓 core_system/web/dist` → ③ `sudo -n systemctl restart dsh-core-system` → ④ 回读 dist commit 自证；全绿=绿字 `已对齐` |
| ①②③④ 任一步失败 | **红字**（含步号与人工兜底命令）+ 退出非零——换装未闭环不静默启动 |
| `cored version` 取不到 commit | 红字提醒「无法自动判定」但不拦启动（前端版本横幅兜底可见） |

失败红字中给出的人工兜底：`bash web/rebuild-console.sh`（#258 一键重建：pin 校验→构建→自证→同步→重启）。

## 3. 参数化（默认值即部署面真值；验收可用临时目录桩跑，不碰在跑实例）

| 环境变量 | 默认 | 说明 |
|---|---|---|
| `START_CORED_DIST_ALIGN=skip` | on | 跳过对齐闸（离线排障） |
| `START_CORED_DIST` | `<插件仓 dist>` | 部署面 dist（dsh 宿主实际服务的目录） |
| `START_CORED_WORKSERVICE` | `<部署根目录>/core_system_workservice` | web 源仓（`web npm run build` 的执行目录） |
| `START_CORED_NPM_BIN` | `<node 根目录>` | node/npm 路径（不赌 PATH） |
| `START_CORED_RELOAD_CMD` | `sudo -n systemctl restart dsh-core-system` | dsh 宿主重载命令 |
| `START_CORED_BIN` | `<工具根目录>/cored` | cored 二进制（`version commit=` 判定源） |
| `START_CORED_LOG` | `<状态目录>/start-cored.log` | 构建细节与对齐台账落盘处 |

## 4. 验收记录（2026-12-09，桩环境；真机验证随下次换装执行）

- `bash -n scripts/start-cored.sh` 语法通过；
- 桩 cored/桩 npm/临时 dist 四场景：
  1. commit 不一致 → 自动 build+rsync+重启+回读 → 绿字「已对齐」，dist/version.json 已更新；
  2. 已一致 → 快速通过，**未触发重建**（build 产物未生成）；
  3. build 产物仍是旧 commit → 红字「失败④：回读不一致」+ 退出非零；
  4. `START_CORED_DIST_ALIGN=skip` → 台账记 skip，闸不跑。

## 5. 背景（为什么有这道闸）

#434 实证（77 换装，13:0xZ）：cored 升到 9548589，web/dist 还是 1af96d9 时代构建 →
console 顶部黄条「前端构建 1af96d9 与后端运行 9548589 版本不一致——部署未对齐」常驻。
横幅检测功能本身正确（抓到了真错），错在换装流程：dist 重建 + rsync + 重启宿主三步靠人
记得。本闸把「换装三步」收进启动脚本一步闭环，失败显式红字非零退出。

## 附录：历史手工三步（已被对齐闸取代，仅离线排障时手工使用）

```bash
cd <部署根目录>/core_system_workservice/web
export PATH=<node 根目录>:$PATH
npm run build
rsync -a --delay-updates dist/ <插件仓 dist>/
sudo systemctl restart dsh-core-system
```
