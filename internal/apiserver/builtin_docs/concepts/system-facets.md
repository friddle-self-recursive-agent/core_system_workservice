# 系统、切面与管理分组

系统通过 `ServiceDesc.spec.domains` 加入多个工作台，同一切面可以接入多个系统。默认切面为 `devops`、`dev`、`user`、`core`。`spec.scopes` 中的 `workbench: true` 可增加工作台。`system` 仅指该切面的基础系统。权限隔离和历史资源仍按原有对象键处理。

系统分类默认使用 `system_group`。分组写入 `metadata.serviceGroup`，每个系统一个组，缺省归入未分组。改变分组不改变工作台、权限、路由或存储。

```yaml
metadata:
  serviceGroup: products
spec:
  domains: [devops, dev, user, core]
  pages:
    - {name: 源码, scope: dev, ref: Ref/global/sample-code}
    - {name: 指标, scopes: [core, devops], ref: https://example.org/metrics, fio_embed: true}
```

工作台默认保留下拉切换。「系统分组」保留普通 ref，点击时在新标签页打开。「系统页面」只收录明确声明布尔值 `fio_embed: true` 且指定当前切面的页面。单切面使用 `scope`，多个切面使用 `scopes` 数组。两者取并集，去重后只保留系统已加入的切面。Welcome 下只出现指定了 `core` 的内嵌页。省略页面切面时仅保留分组里的外链。简写 `spec.ref` 配合 `spec.fio_embed` 时使用显式声明的 `spec.domains`。

普通内嵌页面在沙箱里打开，保留新标签页入口。显式设置 `spec.scopes[].systemPage` 为 `系统名/页面名` 且只匹配一项时，选择该切面直接打开目标。

## 合同观测

agent.inner 的商业工作台使用 `bussinses`，页面声明也接受 `bussiness` 和 `business`。在 sybran-kol-contract 的 `spec.pages` 中增加以下页面。

```yaml
- name: KOL 合同观测
  scopes: [bussinses]
  fio_embed: true
  ref: https://sybran-kol-contract.inner.code27.cn/
  adapter: sybran-kol-contract
```

观测页按创建时间统计未删除合同的当前状态。Fio 要求登录并拥有 `bussinses` 和 `systems/sybran-kol-contract/observation` 两个域的 read 权限。cored 通过 `FIO_KOL_TOKEN` 读取集群内适配器的汇总，只传计数与统计时间。ref 用于打开原合同系统，访问原系统仍需该系统的登录和权限。

## 仓库引用

监控的 `repositoryRefs` 条目用 `urlRef: Ref/global/sample-code`。对应 Ref 使用 `spec.resolve.system: stand-developer-system`、`type: code` 和 `params: {project: org/project, providerRef: Provider/global/onedev}`。开发系统使用该 Provider 的 `config.webBaseUrl` 解析项目地址，未指定时取 `config.baseUrl`。认证材料单独由 Provider 的凭据引用管理。
