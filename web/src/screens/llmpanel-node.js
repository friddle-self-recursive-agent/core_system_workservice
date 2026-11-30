/* llmpanel-node.js —— issue #201 节点×快照的纯函数小面（workflow-parts 行数守护 R-ENG-7
 * 的拆分件，零 DOM 依赖——node 单测机械直测口径）：
 *   - nodeSnapshotsOf：run.llmSnapshots 按节点过滤（key 精确优先，同名 name 回退一次——
 *     引擎写侧落 node.name 词形，key 同名多节点带 # 后缀）；
 *   - wfNodeDeclaredRefs：节点声明 ref 集合归一（globalRuleRefs/ruleRefs/refDocs/refRules）。 */

/** run.llmSnapshots → 本节点快照行（缺席=空数组，读侧显式注记旧代 run 不冒充）。 */
export function nodeSnapshotsOf(run, node) {
  const rows = run && Array.isArray(run.llmSnapshots) ? run.llmSnapshots : [];
  const hits = rows.filter((s) => s && (s.node || '') === node.key);
  if (hits.length) return hits;
  if (!node.key) return [];
  // 同名多节点（key 带 # 后缀）回退按 name 匹配一次——引擎写侧落 name 词形。
  const hit = rows.find((s) => s && (s.node || '') === node.name);
  return hit ? [hit] : [];
}

/** 节点声明 ref 集合（globalRuleRefs/ruleRefs/refDocs/refRules 归一——对照「声明了但未注入」）。 */
export function wfNodeDeclaredRefs(node) {
  return [node.globalRuleRefs, node.ruleRefs, node.refRules, node.refDocs]
    .reduce((acc, x) => acc.concat(Array.isArray(x) ? x : []), []).map(String).filter(Boolean);
}
