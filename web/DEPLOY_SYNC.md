# 前端变更 → 部署面 GUI 同步闸（issue #107 ③）

## 权威与链路

- **源码权威**：`core_system_workservice/web/`（本仓）。
- **部署载体**：`core_system_dsh_plugin` 的 `core_system` submodule（整个 `web/dist/` 目录），
  或环境变量 `CORE_CONSOLE_WEB_DIST` 指向的 dist 目录（plugin 侧 `CORE_CONSOLE_WEB_DIST` 同词形）。
- **产物形态（#260）**：入口 `console.<hash8>.js` + 各屏 `chunk-<name>.<hash8>.js` + `boot.<hash8>.js`
  + `console.<hash8>.css` + 外置 `.map`；`version.json` 落 entry/boot/css/chunks manifest。
  `console.js`/`console.css` 只是兼容别名（boot 启动器/样式副本）。部署面静态白名单必须放行
  整个目录的 `.js/.css/.json/.map`（带路径遍历拒绝），不能继续硬编码三个文件名。
- **同步步骤**：`cd web && npm ci && npm run build` → 将 `web/dist` 刷新到部署载体 →
  submodule pin 提交 → 部署面重启/换装 → `npm run check:deploy-sync` 全绿。
- **闸语义**：只读扫描两侧 dist/*.js（入口+全部 chunk）比对「源码侧已实现 issue 的可判定标记」的在场/退场；
  任一不一致即非零退出，证据直接打印到 stderr。**已实现 ≠ 用户可见**，闸就是把这条缝变成机械失败。

## 对账清单（已实现 but GUI 需逐条复核）

| issue | 源码侧实现证据 | 部署面判据（闸中 token） | 期望 |
| --- | --- | --- | --- |
| #260 前端产物分块 + 内容哈希 + 长缓存 | `web/esbuild.mjs`、`web/test/issue260-console-chunks.test.mjs`、`internal/apiserver/console_static_test.go` | `version.json` manifest 的 `assets.entry`/`assets.chunks` + `chunk-*.<hash8>.js` | present |
| #77 首页孤立图片按钮退役 | `web/test/w7home_no_image.test.mjs`、`web/src/screens/home.js` 无 `data-home-img` | `data-home-img` | absent |
| #105 首页「最近会话」区块退场 | `web/test/w5home_no_recent.test.mjs`、`home.js` 无 `home-recent` | `home-recent` | absent |
| #107 console 自有业务首页 | `web/src/screens/home.js`、`web/test/home.test.mjs` | `home-entries` | present |
| #107 版本/commit 读面 | `internal/apiserver/routes_version.go`、`web/src/core/api.js` | `v1/version` | present |
| #107 deploy-system 入口 | `web/src/main.js` NAV_TREE、`web/src/screens/deploy_status.js` | `deploy-status` | present |
| #162 tag 点开对象清单 + service/docType 两组 tab + #161 行摘要 | `web/src/screens/tags.js`、`web/test/issue162-tags-tabs.test.mjs` | `data-service-tab=` | present |
| #163 设计文档「修改文档」主通路入口 | `web/src/screens/misc.js`、`web/test/issue163-designdoc-chat.test.mjs` | `data-dd-chatfix` | present |
| #156 对象清单重排（scope 胶囊/服务 tab/左右布局） | `web/src/screens/objects.js`、`web/test/issue156-objlist-layout.test.mjs` | `objlist-cols` | present |
| #242 安装失败回滚 + 从失败步重试 | `web/src/screens/setup.js`、`web/test/issue242-setup-rollback.test.mjs` | `data-act="retry"` | present |
| #137 三段式 scheme 全景可配（composer/canEditDoc/LLM/结构/特殊要求） | `web/src/screens/session-stages.js`、`web/test/issue137-session-scheme.test.mjs` | `data-stage-scheme-composer` | present |
| #137 S1 结构化上下文文档（基础命令/Index/TagCtxShard） | `web/src/screens/session-stages.js`、`web/test/issue137-session-scheme.test.mjs` | `data-ctxdoc` | present |
| #137 禁插对话段 composer 显隐（S1/S3 off、S2 on） | `web/src/screens/chat.js`、`web/test/issue137-session-scheme.test.mjs` | `data-cc-composer-off` | present |
| #137 旧「预算执行」词形退役 | `web/src/screens/chat-stage.js`、`web/test/issue137-session-scheme.test.mjs` | `预算执行` | absent |
| #137 旧「属性回整」词形退役 | `web/src/screens/session-stages.js`、`web/test/issue137-session-scheme.test.mjs` | `属性回整` | absent |
| #136 会话屏一批（停止→结束/图片框/字号/引用右栏/列表收起） | `web/src/screens/chat-*.js`、`web/test/issue136-chat-batch.test.mjs` | `data-cc-refs` | present |
| #234 发送链路反馈（disabled/loading/失败可见/成功才清草稿）+ 会话行复制深链 | `web/src/screens/chat*.js`、`web/test/issue234-chat-send.test.mjs` | `chat-li-copy` | present |
| #239 内置会话详情页隐藏 dsh 专有 chrome（Agent 流程/步数/预算） | `web/src/screens/chat-{stage,dock,stream,state}.js`、`web/src/screens/session-stages.js` | `data-cc-builtin` | present |
| #235 对话上下文引用上屏：ContextPack 摘要卡 + 空态原因 | `web/src/screens/chat-dock.js`、`web/test/issue235-ctx-summary.test.mjs` | `data-cc-ctx-summary` | present |
| #152 run 节点类型化报告 | `web/src/screens/workflow-node-report.js`、`web/test/issue152-run-node-report.test.mjs` | `data-rn-report` | present |
| #244 Publishing 派发失败证据可展开（connector/op/params/HTTP 错误） | `web/src/screens/workflow-runs-ui.js`、`web/test/issue244-publish-evidence.test.mjs` | `data-wf-fail-evidence` | present |
| #243 内置自装模板（cored+文档库）置顶 + 已装机器升级（digest/停机窗口/失败恢复上一版本） | `internal/setup/selfinstall.go`、`web/src/screens/setup.js`、`web/test/issue243-setup-self-install.test.mjs` | `data-cc-setup-self` | present |
| #240 推荐组件可执行规格（镜像可校验 + 容器端口分列 + 卷/环境/健康路径 + 就地编辑） | `web/src/screens/setup.js`、`web/styles/setup.css`、`web/test/issue240-setup-spec.test.mjs` | `data-cc-setup-spec` | present |
| #241 初始化向导执行模式条（模拟/真执行可辨 + socket 不可用提前提示） | `web/src/screens/setup.js`、`web/styles/setup.css`、`web/test/issue241-setup-exec.test.mjs` | `data-cc-setup-exec` | present |
| #249 自安装模板网络配置（extraHosts/代理 env/额外网络 + 装后自检） | `internal/setup/{setup,spec,exec,netcheck}.go`、`web/src/screens/setup.js`、`web/test/issue249-setup-network.test.mjs` | `data-cc-setup-network` | present |
| #255 LLM 指标页（llm-metric-system 声明 / 建实例 / 一键安装 / metric-query） | `internal/metricsystem/`、`web/src/screens/magpie-metric.js`、`web/test/issue255-magpie-metric.test.mjs` | `data-cc-magpie-metric` | present |
| #262 magpie-metric 归 devops 工作台（SRE tab 直达 + 老深链高亮 devops） | `web/src/main.js`、`web/src/screens/devops-tabs.js`、`web/src/screens/{devops-sre,magpie-metric}.js`、`web/test/issue262-devops-metric-nav.test.mjs` | `data-devops-tabs` | present |
| #248 自安装容器带宿主 docker 组 + 装完自检新实例可自管（execReady） | `internal/setup/{exec,selfcheck}.go`、`web/src/screens/setup.js`、`web/test/issue248-setup-docker-group.test.mjs` | `data-cc-setup-selfmanage` | present |
| #233 对话三段式 step 骨架（命令折叠/产出区/状态条停止继续） | `web/src/screens/chat-{nodes,views,stage,stream}.js`、`web/test/issue233-chat-steps.test.mjs` | `chat-step-out` | present |
| #232 会话目标对象绑定 + 定稿草稿（去审批/docApply） | `web/src/screens/chat-target.js`、`web/test/issue232-chat-target.test.mjs` | `data-cc-target-bind` | present |

> 清单只列**有源码侧证据**的条目；视觉美化等暂缓项（本批「前端一批」中的纯美化项）不进闸，
> 不把「未处理」冒充「已实现但 GUI 未更新」。复核结论以闸的实际输出为准，本表不预置通过结论。

## 已知边界

- 闸比对的是 bundle 中可判定标记，不校验像素级视觉；视觉项仍需人工打开 GUI 复核。
- 部署面 dist 缺席（旧检出未构建 / env 指错）时闸直接失败并打印路径，不静默跳过。
- 本仓只负责源码与闸；submodule pin 与部署面刷新由对应仓的 push/部署链完成。
| #250 全局镜像源/网络代理配置页 + Provider 抽屉 kind 选择 | `web/src/screens/network.js`、`web/src/screens/network-config.js`、`web/src/screens/workflow-studio.js`、`web/src/screens/objects.js` | `data-cc-network` | present |
| #254 SSO 登录页（authentik 账号密码跳转）+ 顶栏登录态 | `web/src/screens/login.js`、`web/src/main.js`、`internal/apiserver/routes_auth.go`、`connectors/usersysso/` | `data-sso-login` | present |
| #261 Skill 面（对话式创建 + global skill 清单/启停；network 退到 Provider 面） | `internal/skill/`、`internal/apiserver/skills_face.go`、`web/src/screens/skills*.js`、`web/src/main.js`、`web/test/issue261-skills.test.mjs` | `data-cc-skills` | present |

## 6. 跨仓链：#258 插件子仓 pin + 产物自证 + 一键重建

#107/#110 的闸只覆盖「本仓源码 → 本仓 dist → 部署 dist」，没有覆盖
「workservice main → 插件仓 `core_system` 子仓 pin → `web/dist`」这条跨仓链。
结果是：main 合了、cored 重启到最新，插件仍从旧 pin 的 dist 读前端，用户看到两天前的 UI；
壳页 `console.js?v=<mtime>` 在容器里还可能是 1970，等于没有版本信息（#258）。

### 6.1 产物自证版本（构建器负责）

`web/esbuild.mjs` 现在同时写三处：

- `console.js` 头部 `var __BUILD__ = {commit, time, version, describe, pin, branch, dirty}`——
  不加载模块也能从浏览器控制台/curl 看出线上是哪版；
- `dist/version.json`：`commit` / `shortCommit` / `buildTime` / `builtAt` / `pin` / `repo` /
  `branch` / `dirty` / `injected`（`pin`=本次构建所用源码 commit，部署时应等于插件子仓 pin）；
- 既有 esbuild define（`__FIO_VERSION__` / `__FIO_COMMIT__` / `__FIO_DESCRIBE__` / `__FIO_BUILD__`）
  不变，侧栏底角 `Fio vX.Y.Z (短sha)` 继续读同一份值。

插件侧白名单已放行 `version.json`，线上读面：`/core-console/assets/version.json`
（插件壳页同目录静态面；插件仓若提供 `/core-console/version`，应读同一份 payload）。
cored 运行期版本仍是 `GET /v1/version`。两者 commit 不同时，控制台顶部显示黄条
`前端构建 … 与后端运行 … 版本不一致——部署未对齐，请重建控制台。`（`data-ver-drift`）。

### 6.2 pin 跟随校验（CI/部署自检负责）

```bash
# 在 workservice 仓根执行；只读、零网络
node web/check-console-pin.mjs --max-behind 1
node web/check-console-pin.mjs --plugin ../core_system_dsh_plugin --base origin/main
node web/check-console-pin.mjs --dist /path/to/web/dist --require-dist   # 部署面自检
node web/check-console-pin.mjs --api http://127.0.0.1:PORT --require-dist  # 再核 cored /v1/version
```

判定：

- 插件仓 `git ls-tree HEAD core_system` 的 pin 与 workservice 主线一致，或落后 ≤ `--max-behind`；
- `dist/version.json` 必须 `injected=true` 且 `commit` 与 pin 同一提交（短 sha 前缀相等即可）；
- 分叉/缺 pin/落后超限/产物 commit 不匹配 → 非零退出，直接打印证据；
- 可选 `--api` 再读 cored `GET /v1/version`，运行 commit 与 pin/dist 不一致也算失败。

`web/check-deploy-sync.mjs` 已接入同一组判定：`npm run check:deploy-sync` 除了既有 token
对账，还会核 pin 与 version.json。离线/无插件仓的开发环境可 `CONSOLE_SKIP_PIN=1` 只跑 token 对账。

publish 相位自动跟随（可选，二者取一）：

```bash
bash web/bump-console-pin.sh --to origin/main --push  # 本地 bump + commit + push 插件仓 main
bash web/rebuild-console.sh --no-restart               # 再重建 dist（或交给部署机）
```

CI 接线（推荐独立 job，落后即红）：

```yaml
- run: cd web && npm ci && npm run build
- run: node web/check-console-pin.mjs --plugin ../core_system_dsh_plugin --base origin/main --max-behind 1
```

### 6.3 一键重建（部署机负责）

```bash
bash web/rebuild-console.sh --dry-run   # 只校 pin + 打印构建/同步/重设计划
bash web/rebuild-console.sh             # submodule update --init → npm ci → build → 自证 → 同步 → 重启 dsh
bash web/rebuild-console.sh --no-restart # 只重建产物
bash web/bump-console-pin.sh              # pin 落后时先 bump 插件子仓指针（--push 才推）
```

脚本顺序固定：**先校 pin，再构建**（不拿旧 pin 构建新产物）；构建后读 `dist/version.json`
校验 commit==pin；同步时**整目录复制**（入口/`boot.*`/`chunk-*`/`.map`/`version.json`，
只拷 `console.*` 会让分块 import 404 白屏），并按 manifest 逐项核对部署面资产齐备；
同步后再校验一次；最后才 `systemctl restart dsh-core-system`（cored 重启
不改变前端，控制台是插件侧静态产物）。部署机如需入库脚本，可在 deploy 子仓加
`deploy/rebuild-console.sh` 薄封装转调本脚本（该子仓当前尚未提供）；本仓权威实现是
`web/rebuild-console.sh`，部署机直接调它即可。

### 6.4 验收对应

- pin：`node web/check-console-pin.mjs` 退出 0（或 CI job 绿）；落后超限时红；
- 产物：`dist/version.json` 带 `commit/builtAt/pin`，`console.js` 头部有 `__BUILD__`；
- 线上：`/core-console/assets/version.json`（插件仓若提供 `/core-console/version`，同一 payload）与
  `/v1/version` 的 commit 一致，或页面黄条显式标注差异；
- 活体：重建后 `#/chat` 是会话 list 全屏、名字是任务名（#206/#207）。
