# Desc — llm-metric-system

llm-metric-system 是 magpie 网关的指标系统声明：ServiceDesc 声明部署形态（docker、端口、
卷、`secret:magpie-*` 引用）与指标采集口径；ServiceInstance
`magpie-metric-system-instance` 声明本机真实实例。

## 边界

- 不新造 kind：复用 ServiceDesc / ServiceInstance 与既有安装执行面（`--install-exec=docker` 同族能力）。
- 不在声明面放 token 值：只写 `secret:` 引用与 `env:` 键名。
- 指标源口径由 connectops-magpie 的 `config.metricsUrl / metricsPath` 决定，回执在 `units` 中声明单位。
