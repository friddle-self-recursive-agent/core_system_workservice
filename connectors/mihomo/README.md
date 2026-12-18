# connectOps-mihomo

管理员在「设置 → Provider 树」选择订阅 Secret 和运行方式。订阅地址保存在秘密管理中，只接受 HTTPS 和含 proxies 列表的 Clash/Mihomo YAML。控制器、路由和监听设置均由本地生成。

在 Core 主机安装时先应用 workservice.yaml 和 connector-ops.yaml。内置 HTTP 操作 POST /v1/connectops-mihomo/ensure 接收 JSON。首次调用示例

```json
{"name":"team-mihomo","mode":"cli","secretRef":"secret:team-subscription","port":17890}
```

CLI 在 Linux 安装校验过的二进制并启用 systemd 用户服务。Docker 需要本机 Docker Engine。默认绑定 127.0.0.1。内网监听另需指定本机私有 IPv4 bind 和允许的客户端 IP 数组 clients，Docker 内网模式需要 Linux host 网络。

成功后 Provider/global/team-mihomo-http 的 upstreamRef 指向 Provider/global/team-mihomo。Agent 可将 proxyProvider 指向下游。刷新时只提交 `{"name":"team-mihomo"}`，使用已保存的配置和当前 Secret。HTTPS 验证失败时不发布新地址。上游保留，方便修正 Secret 后重试。

节点包含凭据，运行目录 ~/.local/share/cored/mihomo 下的节点文件应保持私有。停止前先解除 Agent 的引用，再按运行方式停用 cored-mihomo-<名称> 用户服务或容器。删除 Provider 文档不会停止操作系统中的服务。
