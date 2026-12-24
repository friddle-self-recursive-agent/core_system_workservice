# 别名（Alias）

[Alias](https://github.com/friddle-self-recursive-agent/core_system/blob/master/concepts/alias.md) 是"稳定名字 → 一个实际对象"的一层间接：引用方写别名，别名指向 Provider、Pool、Selector、ConnectorOps 等实体对象。更换实际对象只改别名的 `spec.target`，所有引用方下次装配自动跟随。

```yaml
kind: Alias
apiVersion: core/v1
metadata: {scope: global, name: short-drama-models}
spec:
  target: Pool/global/short-drama-opencode-pool
```

Agent 侧引用（模型账号选择路径是当前已接入的消费方）：

```yaml
defaultProvider: Alias/global/dsh-primary     # → Provider/global/…
providers: [Alias/global/dsh-second]          # → Provider/global/…
selections:
  - purpose: model
    pool: Alias/global/short-drama-models     # → Pool/global/…
    selector: Selector/global/default
```

## 语义

- 单一目标、禁嵌套：`target` 不得指向 Alias，apply 准入与装配期双闸拒绝。
- 装配期展开：cored 在解析 Agent 装配时把别名替换为目标引用；运行期只见到目标引用与版本。版本同时钉住别名与目标，任一变化都使装配失效并重新装配。
- 不授权：别名不携带凭据，也不放宽目标的授权检查；健康观察记在目标引用上，审计身份一致。

## 巡检与池的关系

别名可以指向 Pool；成员健康巡检（[模型 Provider 说明](model-providers.md#池成员状态巡检)）仍按池成员的目标引用进行，别名不参与观察与轮转。
