# 前端变更 → 部署面 GUI 同步闸（issue #107 ③）

## 权威与链路

- **源码权威**：`core_system_workservice/web/`（本仓）。
- **部署载体**：`core_system_dsh_plugin` 的 `core_system` submodule（`web/dist/console.js` + `console.css`），
  或环境变量 `CORE_CONSOLE_WEB_DIST` 指向的 dist 目录（plugin 侧 `CORE_CONSOLE_WEB_DIST` 同词形）。
- **同步步骤**：`cd web && npm ci && npm run build` → 将 `web/dist` 刷新到部署载体 →
  submodule pin 提交 → 部署面重启/换装 → `npm run check:deploy-sync` 全绿。
- **闸语义**：只读比对「源码侧已实现 issue 的可判定标记」在本地产物与部署产物中的在场/退场；
  任一不一致即非零退出，证据直接打印到 stderr。**已实现 ≠ 用户可见**，闸就是把这条缝变成机械失败。

## 对账清单（已实现 but GUI 需逐条复核）

| issue | 源码侧实现证据 | 部署面判据（闸中 token） | 期望 |
| --- | --- | --- | --- |
| #77 首页孤立图片按钮退役 | `web/test/w7home_no_image.test.mjs`、`web/src/screens/home.js` 无 `data-home-img` | `data-home-img` | absent |
| #105 首页「最近会话」区块退场 | `web/test/w5home_no_recent.test.mjs`、`home.js` 无 `home-recent` | `home-recent` | absent |
| #107 console 自有业务首页 | `web/src/screens/home.js`、`web/test/home.test.mjs` | `home-entries` | present |
| #107 版本/commit 读面 | `internal/apiserver/routes_version.go`、`web/src/core/api.js` | `v1/version` | present |
| #107 deploy-system 入口 | `web/src/main.js` NAV_TREE、`web/src/screens/deploy_status.js` | `deploy-status` | present |
| #162 tag 点开对象清单 + service/docType 两组 tab + #161 行摘要 | `web/src/screens/tags.js`、`web/test/issue162-tags-tabs.test.mjs` | `data-service-tab=` | present |
| #163 设计文档「修改文档」主通路入口 | `web/src/screens/misc.js`、`web/test/issue163-designdoc-chat.test.mjs` | `data-dd-chatfix` | present |
| #136 会话屏批量（已结束词形/图片入口退役/字阶/引用右栏） | `web/src/screens/chat.js`、`web/src/screens/chat-nodes.js`、`web/test/issue136-chat-batch.test.mjs` | `data-cc-refs` | present |
| #156 对象清单重排（scope 胶囊/服务 tab/左右布局） | `web/src/screens/objects.js`、`web/test/issue156-objlist-layout.test.mjs` | `objlist-cols` | present |
| #152 run 节点类型化报告（agent/approval/nodeExecute） | `web/src/screens/workflow-node-report.js`、`web/test/issue152-run-node-report.test.mjs` | `data-rn-report` | present |

> 清单只列**有源码侧证据**的条目；视觉美化等暂缓项（本批「前端一批」中的纯美化项）不进闸，
> 不把「未处理」冒充「已实现但 GUI 未更新」。复核结论以闸的实际输出为准，本表不预置通过结论。

## 已知边界

- 闸比对的是 bundle 中可判定标记，不校验像素级视觉；视觉项仍需人工打开 GUI 复核。
- 部署面 dist 缺席（旧检出未构建 / env 指错）时闸直接失败并打印路径，不静默跳过。
- 本仓只负责源码与闸；submodule pin 与部署面刷新由对应仓的 push/部署链完成。
