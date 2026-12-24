# Scheme 声明、Go 库生成与部署前检查

在 workservice 仓库根目录执行。需要 Go 1.26 和 go.mod 指定的 connectops-gh 依赖。连接器凭据和轮询逻辑直接引用该仓库的 schemelib，使用包含提交 `e285e35` 的 master 或后续版本。Make 默认允许 Go 自动选择工具链，构建镜像使用镜像内的 Go。

## 改一个字段

1. 在下表对应的声明中修改英文键，例如 `imports`。
2. 运行 `make scheme`，查看 `git diff -- schemelib`。将声明、生成物和调用代码放在同一次提交中。
3. 业务代码优先读写强类型字段，如 `schemelib.WorkflowSpec.Imports`。保留未知扩展字段的局部更新使用 `spec[schemelib.WorkflowFieldImports]`。引用对象类型用 `schemelib.KindWorkflow`。
4. 运行 `make scheme-test` 和本次业务逻辑涉及的测试。按核心概念分批合并。

| 来源 | 用途 |
| --- | --- |
| `internal/setup/default_scheme.yaml` | 首启根 Scheme 和内置对象注册表 |
| `scheme_define/session.yaml`、`lifecycle.yaml` | 会话策略与生命周期对象，启动注册和代码生成共用 |
| `scheme_define/overlays.yaml` | documents、lifecycle 扩展运行时声明，compatibility 只供生成旧文档和安装模板使用的字段 |
| `internal/setup/project_guide.yaml` | 项目指南对象与独立的 GuideScheme |
| `internal/workflowcontract/schemes/*.yaml` | 严格工作流和适配器，StrictWorkflow 与引擎内联 Workflow 分开建模 |
| `scheme_define/config.yaml` | 内置连接器的配置结构和读取入口，沿用独立工具的生成格式 |
| `scheme_define/views.yaml` | 读写用的局部结构，不注册成对象类型 |

生成器与对象校验、编辑器共用 `internal/schemedecl` 对字段的解析。开放对象、联合形态及未约束字段按声明保留动态值。可选数值与布尔字段通常用指针区分缺省和显式零值。已发布会话结构保留原有序列化约定。

## 发布前

| 命令 | 检查范围 |
| --- | --- |
| `make scheme-check` | 在内存重新生成，逐文件比较，检查声明摘要和生成器测试。缺文件、多余文件、过期文件都会失败。扫描 cmd、internal、connectors 生产 Go 代码中的 `spec["key"]` 、`obj.Spec["key"]`、`delete`、常用 YAML 取值函数中的手写键和重复的 `yaml:"imports"` 标签 |
| `make scheme-validate` | 校验 go.mod 或 go.work 实际选中的 connectops-gh 配置库，再编译 cored、corectl、nodeexecute-ops |
| `make scheme-test` 或 `make deploy-check` | 加上兼容性检查、临时 SQLite 初始化、内置对象、工作流模板、安装包、连接器和相关业务测试 |
| `make deploy` | 上述检查全部通过后执行显式传入的 `DEPLOY_CMD`，未指定命令时退出并报错 |

`SCHEME` 指向待部署的根 Scheme 文件，优先级高于 `CORE_SYSTEM_SCHEME`。两者都未设置时检查随包的默认文件。检查不连接线上数据库。实例已在数据库中编辑过根 Scheme 时，应使用当前生效版本导出的 YAML。显式路径会规范为绝对路径并通过 `CORE_SYSTEM_SCHEME` 传给部署命令。

```sh
make scheme
make deploy-check SCHEME=/path/to/scheme-runtime.yaml
make deploy SCHEME=/path/to/scheme-runtime.yaml DEPLOY_CMD='./release.sh'
```

最后一行的 release.sh 代表部署方自己的发布命令。仓内的带版本构建、自升级实际执行分支、控制台发布和 Docker 构建均接入 `deploy-check`。自升级在拉取代码后检查。单独使用外部 deploy 子模块的脚本时，需要在入口显式运行检查。

## 从较旧的模板准备副本

```sh
mkdir -p tmp
make scheme-prepare SCHEME=/path/to/previous.yaml OUT=tmp/candidate.yaml
make deploy-check SCHEME=tmp/candidate.yaml
```

生成器仅写入新文件，权限为 0600。副本保留实例配置、自定义类型和已有事件路由，加入缺少的内置类型、可选字段、兼容的枚举扩展、文档和事件声明。字段类型冲突、需要新增必填字段或覆盖已有文件都会失败。YAML 注释和排版会随重新编码变化。审核副本中的新增声明和路由后再选用，部署检查不会自动迁移实例。

## 工具仓的配置库

每个工具在本仓的 `scheme_define/config.yaml` 维护自己读取的字段，运行时直接使用一同提交的生成文件。生成和校验需要旁边的 `core_system_workservice` 工作副本。工具仓内运行以下命令。

```sh
make scheme
make scheme-check
make scheme-test
```

可用 `WORKSERVICE=/path/to/core_system_workservice` 指定生成器位置。使用本地 Go 模块替换的工具仍需按各自 go.mod 布置依赖。生成器只读取定义，不接触凭据和实例配置。

用 `mapReaders: [ConnectorRuntime]` 这类声明为指定类型额外生成字段读取函数。调用者通过回调提供按键取值和兼容逻辑，生成代码负责将各值按声明类型写入字段。类型不匹配的字段保留零值。

```yaml
package: schemelib
types:
  ConnectorConfig:
    - {name: BaseURL, key: baseUrl, type: string}
    - {name: Enabled, key: enabled, type: "*bool", omitEmpty: true}
```

`name` 是导出的 Go 字段，`key` 是 JSON 和 YAML 共用的英文协议名。数据结构和字段常量写入 `schemelib/config_scheme_gen.go`。直接嵌入主项目的源码包填写自身的包名，输出到根目录。保留未知字段的更新操作用生成的字段常量访问原文档。业务默认值、权限检查和密钥解析由工具自己处理。缺失、过期或手写的同名输出会使校验失败。

## 对象、运行时视图与业务扩展

根 Scheme 中显式标注 `builtin: true` 的对象进入内置库。项目的自有类型由项目 Scheme 管理。项目指南、生命周期、会话策略和严格工作流各自从指定源生成，不受根目录的内置标记影响。新增业务类型不需要改动核心生成器。

| 概念 | 读取约定 |
| --- | --- |
| Workflow | 声明校验与运行投影共用 `WorkflowSpecOf[yaml.Node]`，保留标量和映射两种相位。普通读者使用 `WorkflowSpec`。 |
| Provider、Ref | 生成结构描述外层对象。远端机器支持单对象和有序列表。连接器配置和解析参数保留开放映射，读取已知字段时用生成常量。 |
| SessionLog、WorkflowPlan | 会话归档、计划摘要和审批读取使用生成结构。修改单项计划时保留原文扩展字段。 |
| Notification、MirrorSource | 路由读取与安装器分别使用生成对象。独立镜像源覆盖网络 Provider 的同名镜像字段。 |
| DocType | 独立注册文档的 appliesTo 是映射，根 Scheme 的 docTypes 列表行使用字符串。列表行用 DocTypeRegistrationSpec。 |
| Skill | Skill 对象按自身声明生成。Markdown 缓存用 SkillFrontmatterSpec，正文仍然单独保存。 |
| TaskScheme | 生成声明和回滚字段，供准入检查与调用方使用。声明本身不创建执行器。 |

已有实例的自定义对象仍由实例管理。部署检查允许保留额外类型。删除已安装的业务示例前应确认没有对象、引用或自定义字段，再通过版本校验的写入接口更新根 Scheme。

## 枚举和运行时数据

闭合的 Scheme 枚举生成具名字符串类型、常量、Valid 方法和返回副本列表的 Values 函数。有效性检查由相应的准入路径调用。可选值的缺省行为由使用者决定。含占位符的开放声明继续接受扩展值。新增执行单元还要提供执行器并更新 NodeUnits，单独修改枚举不会启用执行。

ServiceDesc 和 Workflow 共享 requires，支持 cli、connectOps、interface、auth、component 和 remote。读取旧文档时，省略 type 按 interface 处理，省略 level 按 must 处理。修改声明后运行 make scheme 和 make scheme-lint。后者检查对象查询、类型判断、嵌套字段和受控的映射编辑，再执行生成库回归测试。

根 Scheme 的 eventTypes 生成内置事件常量。scheme_define/runtime.yaml 只描述运行时消息、触发器、状态和产物类别，不会注册新对象或替换实例的事件表。编辑开放文档时保留未知键，已知键引用生成常量。

### 从以前的根声明升级

这次增加 requires 的扩展字段、trustGate.skipFor、Provider.auth.secretRef，并补齐 Provider.kind 的可用值。旧实例应先用 make scheme-prepare 输出候选文件，再用 make deploy-check 检查。该过程不覆盖已存入实例的根声明。

### 可选的代理管理工具

[Mihomo](https://github.com/friddle-self-recursive-agent/connectops-mihomo) 独立构建和安装。Core 不再包含订阅解析、二进制安装和进程管理。控制台保留原管理员接口，使用已注册的 CLI 和 ensure-v1 协议，只有下游 Provider 写入成功才通知工具确认。未安装时无法新建或刷新代理，现有 Agent 仍可通过 proxyProvider 引用已有代理。多个 Codex Agent 可共用同一个 Provider。跨主机时需保证代理地址可以从实际运行 connectops-codex 的主机访问。
