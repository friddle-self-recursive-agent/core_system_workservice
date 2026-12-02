# Goal — llm-metric-system

让 magpie 网关的 token/耗时/模型分布成为本产品可查询、可安装、可自检的一等指标面：

- 读：按时间窗与维度聚合 token 与耗时，字段与单位在响应中显式声明；
- 写：按标准流程安装 magpie（docker 拉镜像/起容器/健康探查/指标自检），失败可回滚、可重试；
- 凭据：只引用 `secret:magpie-*`，声明面零明文。
