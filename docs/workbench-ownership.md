# console 面 ↔ 工作台 归属表（#262）

工作台是「用户此刻在干什么」的视角，不是目录。新增导航项先查本表：读/写的是 core 的对象、
文档、工作流、治理 → `sys`；装、跑、看运行时 → `devops`；构建/交付链 → `dev`；部署视图 →
`deploy`。路由与归属分离：`#/<route>` 深链可以保留，侧栏归属只由 `web/src/main.js` 的
`NAV_TREE` 决定（`paintNav` 按同一张表切工作台与高亮）。

| 面（路由） | 归属工作台 | 说明 |
| --- | --- | --- |
| `home` / `welcome` / `tasks` / `workflows` / `approvals` / `events` / `issues` / `docs` | `sys` | 主界面入口：开始、总览、工作与流程、Agent 辅助、事件、议题、文档 |
| `chatlist` / `tree` / `tags` / `designdoc` / `obj` / `skills` / `connectors` / `proposals` / `report` / `audit` | `sys`（系统底层） | core 的对象/文档/会话/治理钻取面 |
| `devops-sre` | `devops` | SRE 服务监控（#116） |
| `magpie-metric` | `devops` | LLM 指标：llm-metric-system 声明、建实例、一键安装、metric-query（#255/#262） |
| `workflows` | `devops` | devops 工作台内复用同一工作流运行面（#166） |
| `devops-usage` | `devops` | usage 追踪 plugin（#202，defaultOn:false） |
| `dev-overview` | `dev` | 构建健康/交付闸指标面（#139） |
| `deploy-status` | `deploy` | 部署视图（#107） |
| `network` | 无侧栏归属（Provider 面深链） | 镜像源/网络代理在 `#/network` 保留深链；#261 已从 sys 导航退场 |
| `setup` | 无侧栏归属（初始化向导） | 首次安装/升级流程，不占工作台导航 |

判据：页面读的是 `llm-metric-system` / `magpie-metric-system-instance` 这类运行时声明，
或是容器/端口/健康检查/指标端点 → `devops`；页面读的是 core 对象/文档/工作流/审批 →
`sys`。`devops` 工作台内的页面统一带 `devopsTabsHtml()` tab 条（SRE 服务监控 / LLM 指标），
页头仍由各页 `screenHead` 唯一渲染（R-UX-11）。
