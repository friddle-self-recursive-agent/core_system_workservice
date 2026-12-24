# 安装问答模式

这个包将指定作用域的会话固定为问答模式。它可以解释、澄清和回答问题。需要的上下文缺失时，会话会说明原因。

定义见 [ChatMode](https://github.com/friddle-self-recursive-agent/core_system/blob/master/concepts/chat-modes.md)。

要安装到全局，使用现有对象 Apply：

```console
corectl apply -f docs/chat-modes/talk/mode.yaml --kind ChatMode --scope global --name chat-mode-talk
```

也可以只安装到已配置的系统作用域。以下使用 `sales` 作为作用域示例：

```console
sed 's/^  scope: global$/  scope: sales/' docs/chat-modes/talk/mode.yaml |
  corectl apply -f - --kind ChatMode --scope sales --name chat-mode-talk
```

现有会话在下一次请求时读取新的声明。SQLite 文档库可用对象删除入口卸载：

```console
corectl delete ChatMode/sales/chat-mode-talk --yes
```

配置系统模板时，先 Apply 下方的 Template 对象，再将其引用追加到现有系统的 `ServiceDesc.spec.chatModeTemplateRef`。其他系统沿用各自的配置。

```yaml
apiVersion: core/v1
kind: Template
metadata:
  name: sales-chat
  scope: global
spec:
  appliesTo: servicedesc
  chatModes:
    - {mode: talk, level: must}
    - {mode: task, level: optional}
    - {mode: doc-edit, level: disable}
```

系统声明引用 `chatModeTemplateRef: Template/global/sales-chat`。若系统模板仍要求已卸载的模式为 `must`，该作用域会提示缺少模式。卸载必选模式前调整模板要求。
