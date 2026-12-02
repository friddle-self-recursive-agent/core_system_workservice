# 首启向导·页面安装验收单（v1，2026-12-02）

目标：**不碰命令行**，只用页面把一台干净机器装到「能对话、能看 run、能查版本」。

> 现状（2026-12-02）：①-④ 已通；⑤⑥ 未通，卡在 #240（推荐规格不可执行）、
> #243（缺「装本系统自身」模板）、#241（页面看不到执行模式）；⑧ 已实现（#242：失败逆序回滚 +
> run history rollback 行 + 失败步「重试这一步」，单测覆盖，真机 docker 待复验）。本单同时是这些 issue 的验收口径。

## 前置
- 干净机器（或清空 `/srv/cored`），docker 可用。
- 若是「真执行」验收，部署需带 `--install-exec=docker` 且挂载 `/var/run/docker.sock`。

## 步骤与判据

| # | 动作（全在页面） | 通过判据 | 现状 |
|---|---|---|---|
| ① | 打开 `http://<host>:<port>/console`（无 scheme、无 Provider） | 自动落 `#/setup`，不是白屏/报错页 | 通 |
| ② | 第 1 步填 baseUrl/model/key，点「测试连通」 | 绿条「通了 · <延迟>ms · <回文>」；key 只回尾四位 | 通 |
| ③ | 第 2 步「解析指南」 | 一段人话总结 + 4–8 条动词开头的落地步骤；追问恰好两问 | 通 |
| ④ | 第 3 步选目标与规模 | 选项具体可点；未选齐时「下一步」不可点 | 通 |
| ⑤ | 第 4 步「推荐组件」 | 每个组件都有：可拉取的镜像、容器内端口、宿主端口（且未占用）、卷、健康路径；页面可就地改 | 未通（#240） |
| ⑥ | 点「提交安装」 | 头部显示执行模式（模拟/真执行）；真执行时步骤 `mock=false` 且 result 是真实命令输出 | 未通（#241） |
| ⑦ | 装完 | `curl :36711/v1/version` 有版本；`#/home` 可打开；`#/chat` 发一句话能进 `#/session/<id>` 并拿到回复 | 部分（本系统自身未由页面装出：#243） |
| ⑧ | 故意失败一次（镜像不存在/端口占用） | 失败步标红 + lastError 原文；已起的容器被回滚（页面显示「已回滚 N 项（容器 X / 镜像 Y）」）；有「重试这一步」；run history 有 rollback 行 | 已实现（#242；单测覆盖，真机 docker 待复验） |
| ⑨ | 装完看 `#/workflows` | 有 `default-task` 的安装 run（involved=Task/global/install-*），可点进详情看相位历史 | 通（#237） |

## 反向判据（出现即缺陷）
- 页面写着「正在装 / 100% / Done」，但机器上没有任何新容器 → 模拟执行未标注（#241）。
- 推荐清单里出现 `fio/*` 之类由模型编造的镜像（#240）。
- 失败后 `docker ps --filter name=cored-inst` 仍有残留（#242 已实现 auto 回滚；出现即回归）。
- 安装 run 的 `dedupKey` 不是 `setup/install-*`（说明没走安装专用入口）。

## 证据留存（每次验收贴这里）
- `GET /v1/setup/state`、`GET /v1/setup/install` 原文
- `GET /v1/workflows/runs?limit=5` 中安装 run 的 history
- `docker ps --filter name=cored-inst`
- 页面截图：步骤 1/4/5 三张

## 证据 · 2026-12-02（commit 7206f2b 部署，112.124.32.5）

- ①-④ 通过；页头固定显示「执行模式：真执行（Docker Engine API）」（#241 落地：`/v1/setup/state`
  返回 `execMode=docker/execReady=true`）。
- ⑤ 通过（#240 落地）：推荐条目带 `containerPort`、`healthPath`、`volumes`、`command`，
  逐项标「镜像可拉取」；nginx 的 80/443 被占被自动剔除并给出人话提示；「组件参数」可就地改 JSON
  后点「校验参数」重算。
- ⑥ 通过：`nginx:1.27-alpine`、宿主 18099→容器 80，三步 `mock=false`：
  `已拉取 nginx:1.27-alpine` / `已启动容器 cored-inst-nginx` / `健康探查 http://127.0.0.1:18099/ → HTTP 200`；
  宿主 `docker ps` 见 `127.0.0.1:18099->80/tcp`，`curl` 200。
- ⑧ 通过（#242 落地）：组件 `web2`(nginx, 18098) + `bad`(busybox, 18096，起来就退出) →
  `phase=Failed`，`rollback={policy:auto, containers:2, items:[container.remove cored-inst-bad,
  container.remove cored-inst-web2]}`，步骤标 `rolled-back`，事后 `docker ps --filter name=cored-inst` 为空。
- ⑦ **未证**：self-install 模板存在且完整（digest `sha256:75e5a5d2…`、named volumes、
  `--scheme/--docs/--ops-db/--secrets-db/--install-exec` 全量 command、健康路径 `/v1/version`、
  `networkMode=host`），镜像本身也能真拉下来；但在本机跑会与本页所在的实例抢 36711，
  需先把页面实例挪到 36710 再让页面装 36711 的规范实例。
