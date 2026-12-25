# 任务契约（TaskTemplate）

[TaskTemplate](https://github.com/friddle-self-recursive-agent/core_system/blob/master/concepts/task-template.md) 是平台与 Agent 的规范沟通契约：派单时指定模板与键值（制定），Agent 可远程拉取模板拿格式（询问），按字段 schema 接收输入、按声明输出键返回回执（返回）。契约不合的派单在绑定时报错，不合的回执按 blocked 处理并给出缺项。

```yaml
kind: TaskTemplate
apiVersion: core/v1
metadata: {scope: global, name: develop-feature}
spec:
  appliesTo: {stage: development}
  fields:
    - {key: repo, required: true, type: string}
    - {key: requirements, required: true, type: text, maxChars: 4000}
    - {key: acceptance, type: text}
  outputs:
    - {key: verdict, required: true, type: enum, values: [done, blocked]}
    - {key: filesTouched, required: true, type: stringList}
    - {key: lessons, type: stringList}
  promptTemplate: "仓库 {repo}。需求：{requirements}。验收：{acceptance}"
```

## 协议三面

- **制定**：工作流节点 `Params.Task = {template: TaskTemplate/global/develop-feature, values: {...}}`。绑定时校验必填键、类型（string/text/int/enum/stringList）、maxChars 与枚举取值；模板版本随装配钉扎，变更即失效重装配。
- **询问**：`GET /v1/task-templates` 列表、`GET /v1/task-templates/{name}` 取单份契约（字段、输出键、提示词模板）。远程执行机经同一 API 拉取，不要求事先内置格式。
- **返回**：会话回执的输出 JSON 按 `outputs` 校验——必填键缺席、类型或枚举不符 = 回执按 blocked 处理并逐键给出缺项；合格键沿既有 outputs 归档路径落 NodeArtifact。

## 内置模板

`develop-feature`、`fix-bug`、`verify-release`、`deploy-system`、`code-review` 五份随程序分发（`internal/sessionpolicy/defaults.yaml`），实例可按同名覆盖。未声明模板的节点维持既有 prompt 形态，零翻转。

## 边界

- 模板只做 `{key}` 占位替换；凭据走 Provider，不进模板值。
- 步骤编排归 TaskScheme，相位迁移归 Workflow；回执三词（verdict/filesTouched/lessons）是既有约定，模板只是把它 schema 化并可按任务定制。
