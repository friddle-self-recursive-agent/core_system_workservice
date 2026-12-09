---
title: "#317 service-session.mjs 部署版与仓内版代际漂移——单一权威源与指纹对账"
tags:
  - {tag: deploy, tag_type: mech}
  - {tag: fingerprint, tag_type: mech}
  - {tag: developer-system, tag_type: domain}
importance: 80
---
# #317 service-session.mjs 单一权威源（部署版 vs 仓内版代际漂移收口）

## 现象与根因（两处根因都在册）

1. **部署侧未版本化孤儿文件**：生产实际执行 `~/bin/service-session.mjs`，靠手工热改演化
   （#312 热补侧车时落 `.bak-312` 备份）；#331/#337 落仓内版，#198/#362/#370 落部署版——
   两侧各自演化必然漂移。
2. **无版本对账机制**：漂移只能人肉 diff 发现（本 issue 即 #312 部署验证时人肉发现）。

## 口径（2026-12-08 实施面）

- **单一权威源 = 仓内 `connectors/dsh/service-session.mjs`**：已追平部署版全部词形
  （contextPack 注入/#198、30s 心跳外显/进度面、模型故障退避重试+modelFailure 分类/2026-12-01、
  spawnSync→异步 spawn、T-SEC-01 Bearer token）并保留仓内增量（#331 回执 sessionId/
  transcriptPath、#337 完成信号 4 次指数退避重试链）＝两侧超集，无任何词形回退。
- **部署面安装**：`connectors/dsh/install.sh` 从仓 pin 安装 `~/bin`（幂等 skip；漂移覆盖前
  先留 `.bak-<前16hash>`——热改可回溯，不留痕的覆盖禁）；安装与启动巡检共用同一份清单词形
  （`ARTIFACTS`，单一事实）。
- **版本对账**：cored 启动时 `cmd/cored/deploy_fingerprint317.go` 逐文件 sha256 对账
  `~/bin` vs `connectors/dsh`，漂移即 `[deploy-fingerprint]` 告警日志（缺口可见，不阻断启动）。
- **纪律**：部署侧禁手工热改宿主会话执行件——改仓 → install.sh 安装 → 重启 cored。

## 已知未收口项（本 issue 范围外，留痕不冒充）

- `.gitmodules` 中 `connectors/dsh` / `deployhealth` 条目为**遗迹**：父仓 index 实为普通
  tree（blob 直 track，`git ls-files -s` 100644 非非 160000），gitmodules 声明与现实分叉；
  另有 `deploy.standalone-backup/` 未跟踪目录残留。涉及拆仓形态与构建部署声明，超出本
  issue 最小面，未改——后续如动，须连带核查 README「主仓=只 pin commit」词形与真实形态。

## 验收锚（#317 期望③）

部署面 `sha256(~/bin/service-session.mjs)` == 仓内 `connectors/dsh/service-session.mjs`
hash：install.sh 安装后两侧一致（安装日志打印前 16 位对账行）；cored 启动指纹巡检日志
`[deploy-fingerprint]` 逐文件报一致/漂移。#312 transcript 侧车行为两侧同词形（超集保留）。
