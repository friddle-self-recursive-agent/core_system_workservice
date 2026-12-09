# workflow 供给链契约（#418）——executor ref 化 + supplyChain + plan-item 成对词形

验收锚：#414 全链；swap 零改动口径 = 换供给端后 workflow 其余零 diff（#401 swap test 收口）。

## 1. 节点 executor ref 词形（供给端可替换）

节点执行通路不再内联绑定 `executor: dsh`（#401 唯一泄漏点——builtin-devops-core 的
plan-design 节点）。ref 词形：

```yaml
phases:
  - name: plan-design
    unit: agent
    op: plan-design
    executor: {ref: "provider-ops/global/<组件名>"}
    outputs: [PlanDoc, ImplDoc]
```

- 词形：`provider-ops/<scope>/<组件名>`（scope 与 metadata.scope 四层物化词同词域：
  `global|builtin|<system>[/<instance>]`）；
- 解析：写路径与 Apply 闸 fail-closed——词形非法或查无对象=拒绝（不静默回落 dsh 内联，
  那正是泄漏面）；组件经 #416 component-install 落位后 ref 命中放行；
- 旧标量词形（`dsh|inner`）存量兼容，零翻转；ref 词形优先。

## 2. spec.supplyChain（组件依赖清单 + pin，Apply 前 preflight 全量校验）

```yaml
spec:
  supplyChain:
    - {component: connectops-codex, pin: v0.1.0}
    - {component: connectops-docs, pin: ">=0.1"}
```

- pin 支持 semver 精确词与 `>=x.y` 约束词；空/`*`=只判在账；
- Apply 时逐项在账判定（`SupplyChainResolver` 注入——market 索引缓存/安装台账）：
  组件不在账或版本不满足 pin=拒绝，依赖满足才放行；
- 解析器缺席=提示不阻塞（词形校验仍是权威闸，不误杀存量）。

## 3. plan-item 成对词形（R-ENG-22 律一/律三）

```yaml
spec:
  planItem:
    doc: <设计文档 diff/正文>
    scheme: <scheme diff/正文>
```

- 成对落稿、成对 verify：doc+scheme 同批一次 Apply；
- 半对（只有 doc 或只有 scheme）=Apply 拒绝——分链落稿正是被收口的泄漏面；
- 一致性判定（律三）：结构面缺省=两侧同非空；语义面由装配层接 judge agent
  （`PairJudge`——doc 声明的变更点必须能在 scheme diff 里找到对应物，反之亦然）。

## 4. 供给端可替换（swap 零改动口径）

供给端组件（executor ref 指到的对象 + supplyChain 清单）与 workflow 逻辑零耦合：

- 换供给端 = 改 `provider-ops/<scope>/<组件>` 指向 + supplyChain 对应行；phases、
  transitions、审批、verify 等其余声明零 diff；
- 引擎对组件只消费 ref 与在账判定两个面，不感知组件实现（组件经 #416 component-install
  落位：scheme 进装配面、CLI 依赖树 install-cli 逐项回执、安装台账落账）；
- builtin-devops-core 本体已按本契约回改：plan-design executor ref 词形（见
  internal/workflow/workflow.go builtin case 注记）。

## 5. 词形清单

| 词形 | 位置 | 判据 |
|---|---|---|
| `executor: {ref: provider-ops/<scope>/<组件>}` | workflow 节点 | 词形+在册 fail-closed |
| `executor: dsh\|inner`（旧） | workflow 节点 | 存量兼容，零翻转 |
| `supplyChain: [{component, pin?}]` | workflow spec | 词形+在账 preflight |
| `planItem: {doc, scheme}` | workflow spec | 成对校验（半对拒绝） |
