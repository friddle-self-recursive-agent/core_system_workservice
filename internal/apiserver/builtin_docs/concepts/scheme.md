# Scheme

Scheme 定义 cored 识别的对象类型、字段和事件，以及运行时默认策略。对象 YAML 通过 `apiVersion`、`kind`、`metadata` 和 `spec` 对应到 Scheme 中的定义。Workflow 的节点配置和对象编辑器里的字段模板都可以沿着这一关系查看。

[出厂 Scheme 快照](#/designdoc/cored-builtin/configuration%2Fdefault-scheme.md)展示启动时读取的基础声明。会话策略类型还会在运行时注册。[实例 Scheme](#/obj/Scheme/builtin/default)展示当前实例中的对象声明。排查行为时，以当前实例配置和单次 Run 留下的执行快照为准。

## 编辑与 Fork

内置方案默认编辑当前版本。提交会在原地址增加版本，最新版本生效。首版受保护。可以选中任意历史版本，用它的正文覆盖当前配置，保存后仍能查阅覆盖前的内容。恢复时核对最新版本，避免覆盖别人刚提交的修改。

Fork 打开一份独立文本，来源可以是当前版，也可以是内置目录中正在查看的版本。打开编辑页和取消都不写入。保存时先预检，再确认目标和差异。已有同名内容或未处理的草稿时保留输入，改用新地址。新对象有自己的历史，来源保留在提交记录中。

- 文档直接编辑 Markdown。目标写成 `仓库/路径.md`，内置文档请存到项目的设计仓。跨项目时核对正文中的归属和引用。
- 方案用 `作用域/名称` 指定新地址。复制时清除版本和内置标记，保留方案正文。直接在文本里写 `imports`、规则和引用。新方案保存后由使用方按地址引用，现有引用保持不变。
- [文档方案](system-doc-scheme.md)可以直接写自然语言规则。选择项目的默认地址会让新规则在该项目生效。其他名称可保存为独立模板。

验收时核对原件版本未变、重名创建被拒、项目规则隔离、引用及多行文字完整保存。动态规则由文档内容决定，编辑器不按预设选项重建声明。

## 会话策略默认值

| 类型 | global 下初始化的对象 | 作用 |
| --- | --- | --- |
| [SessionScheme](sessionscheme.md) | default | 共享 full 记忆、默认规则和 session-context.md |
| [ChatModeScheme](chatmodescheme.md) | default | 默认对话，四种模式，提交需确认 |
| [AgentWorkScheme](agentworkscheme.md) | default | 默认工作，执行并提交产物与经验 |
| [ChatScheme](chatscheme.md)、[WorkScheme](workscheme.md) | 各一个 default | 保留显式引用，兼容已有配置 |
| [MemoryScheme](memoryscheme.md) | default、full | 默认预算和扩充预算 |
| [MemoryMode](memorymode.md) | 无独立初始化对象 | 可用作 memoryModeRef 的目标类型 |
| [RuleScheme](rulescheme.md) | default、system_doc_scheme、workflow_run_policy、sync_flow_policy | 共用规则、项目文档校验与工作流复用 |

合计八种策略、九个初始化对象。ChatMode 是单轮能力对象，另计六种。使用 `GET /v1/session-policy?scope=global` 查看实际解析结果。初始内容与实例可以不同。

会话类型声明来自 `scheme_define/session.yaml`。运行时注册类型，生成器提供共享 Go 结构。默认对象来自 `internal/sessionpolicy/defaults.yaml`。通过字段检查后还要校验引用范围、导入、模式、阶段和产物。
