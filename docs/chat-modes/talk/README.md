# 安装问答模式

这个包将指定作用域的会话固定为问答模式。它可以解释、澄清和回答问题。需要的上下文缺失时，会话会说明原因。

定义见 [ChatMode](https://github.com/friddle-self-recursive-agent/core_system/blob/main/concepts/chat-modes.md)。

使用既有对象写入入口安装。只影响一个业务作用域时，先将清单里的 `metadata.scope` 改为该作用域。

```console
corectl apply -f docs/chat-modes/talk/mode.yaml
```

现有会话在下一次请求时读取新的声明。SQLite 文档库可用对象删除入口卸载，卸载后恢复继承的全局模式或内置缺省。

```console
corectl delete ChatMode/global/chat-mode-talk --yes
```
