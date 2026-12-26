# 交付执行器与回执

系统使用 `spec.delivery` 后，ConnectorOps 的 Agent 请求会带 `payload.delivery` 和 `payload.execution`。前者包含交付单元、阶段、验收项、固定版本与输入摘要，后者标识计划、运行、节点和执行尝试。每个单元的阶段使用已绑定的工作流，复验由独立验证操作执行。

## 对接现有工作区

Linux 或 macOS 主机可以将 `connectors/agentcli/delivery-worker.py` 安装为 ConnectorOps 的 CLI 入口。通过 `CORED_DELIVERY_CONFIG` 指定由主机维护的 JSON 文件。每个仓库使用独立 Git 工作区，操作程序在该仓库根目录以前台进程运行，沿用 ConnectorOps 的标准输入和输出信封。示例路径需按已安装的程序调整。

```json
{
  "repos": {"shop/platform": "/srv/worktrees/platform"},
  "lockDirectory": "/srv/worker-locks",
  "operations": {
    "develop": "/opt/workers/develop",
    "deploy": "/opt/workers/deploy",
    "verify": "/opt/workers/verify"
  }
}
```

锁目录由主机预先创建。包装程序取得仓库锁，检查本轮开始和结束时的 Git 差异，包括已跟踪文件、删除、改名两端和未忽略的新文件。受管源码写入回执包含 `repo`、`paths` 和 `inputDigest`。运行程序负责工作区隔离，以及对发布等外部副作用执行发布前检查。临时构建产物按项目的 Git 忽略规则处理。

配置 `CORED_WORKER_REPORT_URL` 指向控制端 `/v1/agent-questions/webhook/worker`，通过 `CORED_WORKER_REPORT_TOKEN` 读取与控制端一致的 worker 凭据。Kubernetes 可以用 Downward API 注入 `POD_NAME`。执行器会在进程执行期间发送心跳，退出并释放文件锁后返回终态观测。控制端分别展示最近一次观测和正在等待的回执。缺少当前尝试的退出、解锁或会话回执时，受管交付运行保留在恢复检查中。

权限询问沿用 `/v1/agent-questions/webhook`。worker 随问题提供 `run`、`workflow`、`node`、`plan`、`attempt`、`pod` 或 `agentSessionId`，以及 `action`、`target`、`preflight: true`。授权页可据此跳转到运行节点。重试后，旧尝试的询问不能恢复新尝试。

## 复验

远程验证器沿用 ConnectorOps 的 `verificationOperation`。在原有 `verification.run/plan/revision/checks` 之外，返回本次 `inputDigest` 和 `proofs`。每条 proof 的 `criterion`、`owner`、`level` 对应单元配置，`checks` 引用本次成功且附带证据摘要的检查。联调还需要逐方核查业务回执后填写 `receipts`。`checks` 还可附带 `evidence`（可读文字证据）和 `screenshots`（浏览器页面截图引用，支持 `https://`、`http://`、`file://` 或绝对路径）；UI 验收工作流必须返回浏览器页面截图，验收报告页会展示文字与截图，缺少截图的页面不会被视为完整 UI 验收证据。

```yaml
criterion: ORDER-01
owner: orders
level: integration
checks: [settlement-observed]
receipts:
  - {participant: orders, ref: orders/request/39, sha256: "<请求记录的 SHA-256>", correlation: transaction-39}
  - {participant: ledger, ref: ledger/entry/925, sha256: "<入账记录的 SHA-256>", correlation: transaction-39}
```
