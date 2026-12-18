# 集群日志收集与分流

收集已配置集群的日志和事件。判断节点区分代码异常和运维信号，分别交给开发或运维路径，再归档运行证据。验收查看来源工作负载、判定、下游运行和归档结果。

对象键为 `Workflow/stand-developer-system/kube-inner-log-monitor`。

## 上游采集和事件分流

独立的 sybran-resources 采集链与原有 kube-inner-log-monitor 共存。sybran-upstream-collect 每五分钟使用 ConnectorOps 的 inspect。ELK、ClickHouse 读取日志，Kubernetes 读取工作负载与指标，Grafana 读取看板，Ansible 和 tmux 验证开发执行机。逐来源报告覆盖范围、计数和失败原因。采集运行结束不能证明所有来源可用。

测试和压测限定非生产命名空间。BI 全命名空间仅观察，越权或不可达须列出缺口。机器连接、认证、kubeconfig 均用 Provider 和加密 Secret 引用。只读采集与变更凭据分开，Agent、对话、任务参数和证据中均不传密钥或完整日志。

按来源、环境、命名空间、服务、规则和调用位置形成指纹，一小时内去重。MetricThreshold 必须能追溯到采集运行。sybran-service-monitor 验证事件来源、指纹和环境后分流。测试运维使用自动审批子流程，开发问题按[日志级别处理规则](../rule/sybran-log-level-pr.md)收集证据、核对项目和工单身份。空密码拒绝单独归类，保留一般认证拒绝。观察、诊断、已变更、复验通过和等待合并分别记录。

## 测试环境配置恢复

sybran-test-coin-recover 保留独立手动入口，另允许经验证的测试运维父流程调用，自动审批。connectops-kubernetes 的 check-test-binding 和 restore-test-binding 不接收外部参数。仅允许指定测试集群、dev 命名空间、已核对的单副本工作负载和镜像，使用 kubernetes-test-operations 与 rabbitmq-test-coin 两个专用 Provider。前者只供限定操作，通用脚本不能解引用。

先核对当前认证错误及目标资源，服务端预演 Secret 创建和六项引用。已匹配则幂等返回，冲突即阻断。恢复时再次验证前置结果和资源版本，保留现有 Secret。滚动后复核新 Pod、监听启动和错误计数。复核失败且目标版本未变时仅撤销本次新增引用，保留 Secret 供排查。并发变更或回滚失败须单列。队列实际消费者与下个采集窗口另行核对。

### 自动恢复入口

sybran-test-operations 完成诊断后由 connectops-kubernetes 的 route-test-recovery 复核原始事件。节点不读取凭据。仅在原始 ELK 事件为最近 15 分钟内的测试 dev 支付消费者密码拒绝、指纹一致、父链来自 sybran-service-monitor、采集证据和只读检查结果一致时，返回 recover。其他场景返回 advance 归档。模型回复不能授权处置。

recover 通过带 trigger 的 workflow 节点调用 sybran-test-coin-recover 并要求子运行成功。预检和恢复各自重新核对父链及事件。已有引用但仍有认证错误时阻断，保留冲突与复核证据。自动入口不新增事件订阅、定时器或通用集群写权限。按实例工作流明确挂接，未挂接时仍仅手动可用。

## Console 回执

同一会话同一请求的消息已写入转录时，网关超时不能诱导重复派发。送达与业务执行分开显示。节点重试后成功推进应显示重试成功并保留原始失败历史。汇总只报告实际取得的样本、操作和验证证据，未写工单不显示已回写。

## Workflow 页的事件生成视图

一条已有的定时任务负责生成事件，页面不额外启动任务。按「定时触发 → Agent 执行脚本 → 规则分析与去重 → 生成 Event」阅读。采集工作流以 sybran-monitor-reader 的权限调用固定脚本 collect.py，脚本做结构化分析，cored 验证环境并抑制一小时内的重复候选。该路径不依赖语言模型逐行读取日志。ELK、Kubernetes、Grafana 和 ClickHouse 是事件来源。Ansible 和 tmux 仅核查开发机连接，不算采集命中。

每次检查在 NodeResult.result.production 保留来源节点、脚本版本指纹、候选数、抑制数及发布总数。事件引用最多展示前 25 条，计数包含全部发布。MetricThreshold 的 note 保留 sampleRun、sampleWorkflow、sampleNode、connector 和脱敏 finding。无命中也保留运行记录，未完成的节点显示等待回执，读取缺口与有效零值分开。事件详情可回到来源，采集详情可打开本次生成的事件并查看下游执行。

Workflow.spec.eventSource 的 mode 为 scheduled-script，type 为 MetricThreshold，nodes 引用采集节点名。兼容未声明该字段的已有定时采集工作流，只从实际受支持的 inspect 节点推导。脚本及权限由连接器校验，模式字段不接受脚本文本、远端地址或凭据。

### 定时采集在重启后续跑

cored 进程退出会中断正在执行的脚本。普通 ConnectOps 等待 15 分钟后才重试，长于采集周期。启动恢复仅允许 sybran-resources 的 sybran-upstream-collect 定时运行，在同一运行号下重派尚无回执的只读 inspect。核对 Agent、原派发记录、当前节点和空参数，排除已有结果、失败回执、人工修改和变更操作。重派计入原有的一次重试额度，留下 connectops-retry，重复重启不额外重试。已完成的来源保持原回执，恢复节点读取恢复时的样本，继续使用同一小时去重窗口。页面展示跨重启的重试信息，避免将不同时间取得的样本误认为同时采集。
