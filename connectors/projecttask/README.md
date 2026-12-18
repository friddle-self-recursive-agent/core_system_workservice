# 通过 Console 交付系统变更

在系统 Chat 中输入以下两行。实例由 ServiceDesc 与 ServiceInstance 注册，不能由正文相似度推断。

```text
预检任务 ServiceInstance/<scope>/<name>
完整需求、限制、验收方法、发布目标
```

Chat 在正式提交前调用已安装工作流声明的只读 preflight 操作。它读取四份设计文档及其版本，检查实例权限、代码引用、受信 services 绑定、项目 ID、分支基线、验证和发布入口。预检失败时查看当前 Workflow 的 designRef，修复注册后在原会话重试。通过后第一行改用“提交任务”。prepare 会比对摘要，匹配后进入人工审批。

设计节点可设置 params.agentQuestions 为 true。独立的 ask 问题配合 blocked 决策进入智能体提问。作答后由等待中的运行带上问题、原会话号与答复继续。不能通过提问补足审批、映射和权限。普通阻塞及带 checkoutRepository 的操作不自动重入。

## 交接到工作区

在受信任的已配对主机执行 workspace.py。使用 --help 查看参数。Console、Cookie 文件、仓库源站、检出目录、执行器路径和镜像来自操作员本地配置。不要把凭据写到任务正文、仓库或运行日志。

工作区核验同一会话、事件、审批、预检、结果、当前分支与基线。设计节点的短摘要可能被截断，完整正文按同节点快照、会话号、摘要前缀与响应哈希校验。通过后使用 git archive 导出到一个新目录，connectops-codex 仅接收导出目录。--candidate 只允许在批准后的设计等待期间预制未发布的候选变更。发布前应再次读取完整交接并复核差异。

Reporting 表示设计交接。单独运行 workspace.py 只生成导出目录。下面的配对执行器负责测试、按摘要审批、发布和回传。没有实际版本和验收记录时不得报告发布成功。

复核未发布的候选时，可用 --reviewed-patch 传入已检查过的本地补丁，配合 --feedback 指定剩余检查以及允许调整的范围。执行器重新验证原任务，再把补丁应用到相同基线的新导出目录。复核失败不部署，也不能把原有差异计作本次新增修改。

## 接单、审核和发布

在已配对的受信主机上执行 `python3 dispatcher.py <本地配置文件> --watch 30`。去掉 `--watch` 可扫描一次。使用专用状态目录，同一实例只运行一个消费者。配置文件、受信脚本和状态目录由操作员管理，放在检出目录之外，禁止任务作者写入。配置字段如下。

| 字段 | 来源及约束 |
| --- | --- |
| console、cookie、session、firstSeq、workflow、approvers | Console 的 HTTPS 源站、凭据文件路径、会话、开始事件序号、工作流、允许的人工审批主体 |
| binding | 必须与已登记的 service、repo、branch、project、verify、release 完全一致 |
| state、checkout、origin | 持久工作目录、已配对的干净仓库及 HTTPS Git 源站。HEAD、远端分支、预检基线必须相同 |
| image、connector、scope-file | 已安装的工作区镜像、支持源码导出的 connectops-codex、可选的本地限制说明 |
| paths、tests、fixtures | 明确允许改动的单文件相对路径、测试参数数组列表、可选的只读构建产物到相对路径的映射。测试在断网容器里运行 |
| target、releaseAdapter、probe | 目标集群和命名空间（以斜线分隔）、受信发布及独立只读探测可执行文件。不得从导出目录选择这两个程序 |

检查状态目录中对应运行的 `implementation.json`、`review.patch`、`test.log`、`state.json`。运行 `python3 dispatcher.py <本地配置文件> --approve <同次候选摘要>`。绑定源码树、测试日志、预检和配置。仅使用已审核文件创建提交。发布程序依次接收审核后的干净检出目录、原基线和完整提交。它需要校验实际环境、空闲状态、备份和发布范围，并在滚动结束后返回。探测程序接收完整提交与原基线，复核发布日志及镜像、在线版本、健康和负向用例。标准输出返回 JSON，包含 commit、version（前十二位）、image（sha256 摘要）、target、healthy 和 rolledOut。

失败时先看状态。implementing 中断需核对执行器是否已结束，保留现场再处理。testing 可重跑隔离测试。approved 重启时核查远端是否已经收到同一提交。publishing 只会重查发布证据。verified 只回传验收证据，reported 不重复推送、发布或发消息。使用 `--hold-report` 暂缓回传，以便先进行独立验收。

## 配对观测与 Chat 验收

仅让负责发布的受信账户写入 Console 的持久运维目录，配置服务环境变量 CORE_SYSTEM_DELIVERY_EVIDENCE。证据文件由配对主机经现有运维权限原子写入。不要把该目录挂给执行候选代码的容器。Chat 不需要集群管理凭据。

可选 evidence 配置包含 origin（被管理服务的 HTTPS 源站）、kubeconfig、cluster、namespace、deployment、container、consoleNamespace、consoleDeployment、consoleContainer。默认使用原预检文档版本，若已另行审核后更新文档，reviewedDocs 必须明确列出四份相对引用及其新版本。受信探测程序和发布日志必须可供复核。

一次观测执行 `python3 evidence.py <本地配置文件> <运行号>`。配置 evidence 后，dispatcher 的 watch 模式也会为当前分支最新已验收版本定期更新证据。每次复核提交、测试日志、实际 Pod 的 imageID、滚动状态和文档版本，不修改业务服务。历史提交被替换后停止刷新。

在原会话输入 `验收任务 #运行号`。Chat 使用当前授权重新读取仓库和设计版本，命中同一审批和预检后，检查已保存的测试与副本记录，重新请求健康、版本和错误参数。副本记录有效期为十五分钟。缺少、过期、仅有交接或版本不符均无法通过。当前支持版本契约为 GET /healthz 与 GET /releasez?expected=十二位提交前缀。期望匹配、旧版本及非法参数分别返回 200、409、400。版本响应包含 kind 为 release、schema 为 1、version 为实际版本。其他服务契约需要增加相应的通用适配器。

复核时若还需合并经人工审阅的修改，可以在本地配置增加 reviewedPatch。提供 run、source、path、sha256，分别对应运行号、实施回执中的源码导出摘要、本地补丁文件路径和补丁内容的 SHA-256。执行器在隔离检出上合并，仍检查最终文件清单、运行全部声明的测试，再对合并后的候选摘要审批。不要改写原始导出或回执。
