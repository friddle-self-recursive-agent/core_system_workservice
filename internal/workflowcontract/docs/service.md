# Service 节点

[ServiceNode Scheme](../schemes/service.yaml) · [ServiceAdapter](../service.go) · [Workflow](workflow.md)

委托一个已登记的系统完成一项职责，例如在部署目标执行独立检查。`service` 指定 ServiceDesc，`op` 指定能力。服务如何选择 Agent 和工具归该系统管理。Workflow 只消费已承诺的结果。

通过 ServiceSpawner 启动后保存工作单号，排队和运行中只更新等待状态。完成回执必须绑定原工作单、节点尝试、委托方作用域及服务身份。核验最终状态及约定证据后才交回检查报告。服务可在其他机器或进程恢复，不得靠相同服务名匹配最近一条挂起记录。

先按原工作单查询超时作业。重试前需确认旧单停止或支持同一操作键重放。验收应覆盖对方已受理但没有结果、错误工作单、正确回传、迟到重复回传。
