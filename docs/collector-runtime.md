# 定时采集、执行依赖与工单去重

## 运行条件

在启用 NodeExecute 的服务中，Scheme 的 `spec.runtime.collector` 可声明周期性只读采集。配置缺席或 `enabled` 为 false 时不采样。每轮开始时读取配置快照。轮次内并行读取不同来源，由单个写入者更新文件。配置切换时停止处理旧快照的剩余结果。每份检查点只允许一个轮询进程写入，使用可持久化的本地文件系统。

以下是结构示例。上线前将引用改为实例中已授权的对象，并登记与目标 Workflow 一致的 connector 事件路由。路径使用当前操作系统上的绝对路径。

```yaml
collector:
  kind: Collector
  enabled: true
  intervalSeconds: 120
  stateFile: /var/lib/example/collector.json
  agent: Agent/global/reader
  involved: WorkService/global/telemetry
  environments:
    east:
      class: test
      event: ServiceAlert
      workflow: Workflow/demo/triage
  sources:
    - name: metrics-east
      mode: active
      environment: east
      namespaces: [workers]
      provider: Provider/demo/metrics
      ops: ConnectorOps/demo/metrics-reader
      operation: inspect
  filter:
    minCount: 1
    codeRules: [fault]
    opsRules: [alert-*]
    ignore: []
  dedup:
    key: [environment, namespace, service, rule, frame]
    reuseTicket: true
    requireNewEvidence: true
    cooldownSeconds: 600
    quietSeconds: 600
    retainHours: 168
```

## 读取约束

Agent 引用用于读取身份和角色。轮询不调用语言模型。Provider 和 ConnectorOps 必须属于同一作用域，身份必须拥有该作用域的 read 和 call 权限。ConnectorOps 的 config.providers 按环境引用 Provider，workservice 必须与 involved 对应。Provider 需使用 read-only 模式、对应环境、明确的端点和受管文档秘密。只允许对实现 `monitor.Sampler` 的已注册连接器发起 inspect。采集所用凭据不进入事件。

sample 模式要求每条观察有时间，适用于日志。active 模式用于持续告警，没有源时间时按首次观察确定本次告警的时间。stream 模式由现有事件流负责，轮询侧核对匹配的来源、命名空间、读取状态和上次采样时间。不要用本次定时器的启动时间代替上次成功时间。

## 故障与验收

按环境、命名空间、服务、规则和位置计算指纹。过滤后才发布事件，事件中携带稳定工单号和观察时间。检查点分开保存观察、派发、恢复和诊断关闭状态。归档不可用或发布失败时保留原派发位置。连续告警、重复样本和已有活跃 Run 不重复派发。只有完整采集成功后才能通过静默窗口确认告警消失。部分返回只能作为正向故障证据。诊断规则可通过 diagnosticRules 和 adapters 约束缺少证据时的派发。

检查每个来源的 Checked、LastSuccess、Status、Candidates、Published、Suppressed 和 Unsupported。样本不等于缺陷，发布事件也不代表修复成功。验收时核对源数据、事件档案、实际运行和独立回执。

## 节点前置条件

设置 prerequisiteRef 指向同一执行机的 bootstrap 声明。只检查命令或镜像时可以省略 initializer。缺少不可安装的依赖时，在请求模型前退出。声明任何 install 时仍须指定完整的初始化 Agent 和操作绑定。通过检查后才执行节点。

nodeRef 和 nodeRevision 固定已展开的节点定义。生成产物缓存使用节点名、操作名和 specRef 作为键。使用 Go 时可以在独立构建阶段编译并测试程序，再按镜像摘要声明 container.image，用 cli 调用镜像内的可执行文件。保持临时目录原有执行权限，每次运行读取新证据。
