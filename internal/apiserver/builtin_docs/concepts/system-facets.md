# 系统、切面与管理分组

系统通过 `ServiceDesc.spec.domains` 加入多个工作台，同一切面可以接入多个系统。默认切面为 `devops`、`dev`、`user`、`core`。`spec.scopes` 中的 `workbench: true` 可增加工作台。`system` 仅指该切面的基础系统。权限隔离和历史资源仍按原有对象键处理。

系统分类默认使用 `system_group`。分组写入 `metadata.serviceGroup`，每个系统一个组，缺省归入未分组。改变分组不改变工作台、权限、路由或存储。

```yaml
metadata:
  serviceGroup: products
spec:
  domains: [devops, dev, user]
  pages:
    - {name: 源码, scope: dev, ref: Ref/global/sample-code}
    - {name: 指标, scope: devops, ref: https://example.org/metrics, fio_embed: true}
```

工作台默认保留下拉切换。页面不填 scope 时在所属各切面可用，缺省以新标签打开，布尔值 `fio_embed: true` 允许在站内沙箱中显示。显式设置 `spec.scopes[].systemPage` 为 `系统名/页面名` 且只匹配一项时，选择该切面直接打开目标。系统只提供一个页面时也可用 `spec.ref` 和 `spec.fio_embed`。

## 仓库引用

监控的 `repositoryRefs` 条目用 `urlRef: Ref/global/sample-code`。对应 Ref 使用 `spec.resolve.system: stand-developer-system`、`type: code` 和 `params: {project: org/project, providerRef: Provider/global/onedev}`。开发系统使用该 Provider 的 `config.webBaseUrl` 解析项目地址，未指定时取 `config.baseUrl`。认证材料单独由 Provider 的凭据引用管理。
