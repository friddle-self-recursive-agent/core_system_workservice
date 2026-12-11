# 安装会话页面自检

将 `workflow.yaml` 中的控制台地址和路径设为要验收的部署页面，再用以下命令安装。会话页的「页面自检」通过现有人工启动接口运行此工作流。部署须提供页面审计运行器、视觉模型和报告模板。

此工作流只读取配置页并生成截图与 VerifyReport。自动触发保持关闭。每次运行的来源记录对应会话，回到会话详情可打开运行与报告。

```console
corectl apply -f docs/chat-modes/self-check/workflow.yaml --kind Workflow --scope global --name chat-page-self-check
```
