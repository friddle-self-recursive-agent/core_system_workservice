# 集群日志收集与分流

收集已配置集群的日志和事件。判断节点区分代码异常和运维信号，分别交给开发或运维路径，再归档运行证据。验收查看来源工作负载、判定、下游运行和归档结果。

对象键为 `Workflow/stand-developer-system/kube-inner-log-monitor`。

## 上游采集和事件分流

独立的 sybran-resources 采集链与原有 kube-inner-log-monitor 共存。sybran-upstream-collect 每五分钟使用 ConnectorOps 的 inspect。ELK、ClickHouse 读取日志，Kubernetes 读取工作负载与指标，Grafana 读取看板，Ansible 和 tmux 验证开发执行机。逐来源报告覆盖范围、计数和失败原因。采集运行结束不能证明所有来源可用。

测试和压测限定非生产命名空间。BI 全命名空间仅观察，越权或不可达须列出缺口。机器连接、认证、kubeconfig 均用 Provider 和加密 Secret 引用。只读采集与变更凭据分开，Agent、对话、任务参数和证据中均不传密钥或完整日志。

按来源、环境、命名空间、服务、规则和调用位置形成指纹，一小时内去重。MetricThreshold 必须能追溯到采集运行。sybran-service-monitor 验证事件来源、指纹和环境后分流。测试运维使用自动审批子流程，开发问题按[日志级别处理规则](../rule/sybran-log-level-pr.md)收集证据、核对项目和工单身份。空密码拒绝单独归类，保留一般认证拒绝。观察、诊断、已变更、复验通过和等待合并分别记录。

## 测试环境配置恢复

sybran-test-coin-recover 为独立手动入口，自动审批。connectops-kubernetes 的 check-test-binding 和 restore-test-binding 不接收外部参数。仅允许指定测试集群、dev 命名空间、已核对的单副本工作负载和镜像，使用 kubernetes-test-operations 与 rabbitmq-test-coin 两个专用 Provider。前者只供限定操作，通用脚本不能解引用。

先核对当前认证错误及目标资源，服务端预演 Secret 创建和六项引用。已匹配则幂等返回，冲突即阻断。恢复时再次验证前置结果和资源版本，保留现有 Secret。滚动后复核新 Pod、监听启动和错误计数。复核失败且目标版本未变时仅撤销本次新增引用，保留 Secret 供排查。并发变更或回滚失败须单列。队列实际消费者与下个采集窗口另行核对。

## Console 回执

同一会话同一请求的消息已写入转录时，网关超时不能诱导重复派发。送达与业务执行分开显示。节点重试后成功推进应显示重试成功并保留原始失败历史。汇总只报告实际取得的样本、操作和验证证据，未写工单不显示已回写。
