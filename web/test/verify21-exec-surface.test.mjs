/* verify21 —— #21 执行面三值同源 + R-UX-3 人话复核：
 * 头部徽标与「执行用到的连接」段同读 wfExecState；骨架缺席不推未绑定；
 * 用户可见注记零裸配置项 CORE_SYSTEM_CONNECTOPS_RUN。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { wfExecState, wfFlowNodesHtml } from '../src/screens/workflows.js';
import { setLocale , ensureLocale } from '../src/core/i18n.js';

/* #260：EN 词典改为按需装载——测试先显式预载，再跑原有断言。 */
await ensureLocale('en');

const WF = { execution: { state: 'bound', connector: 'connectops-gh' }, executionFlow: [] };

test('#21 三值判定：声明+引擎开=bound / 声明+引擎关=partial / 无声明=unbound', () => {
  assert.equal(wfExecState(WF, true).state, 'bound');
  assert.equal(wfExecState(WF, false).state, 'partial');
  assert.equal(wfExecState(WF, undefined).state, 'partial', '门态缺席=诚实降级 partial，不冒充已挂接');
  assert.equal(wfExecState({ execution: {} }, true).state, 'unbound', '引擎开但无声明仍 unbound');
  assert.equal(wfExecState(null, true).state, 'unbound');
});

test('#21 骨架缺席不推未绑定；bound/partial 注记零裸配置项（R-UX-3）', () => {
  const bound = wfExecState(WF, true);
  const partial = wfExecState(WF, false);
  const unbound = wfExecState({ execution: {} }, true);
  for (const st of [bound, partial, unbound]) {
    assert.doesNotMatch(st.note, /CORE_SYSTEM_CONNECTOPS_RUN/, '裸配置项不入界面: ' + st.note);
    assert.doesNotMatch(st.note, /待接线/);
  }
  assert.match(bound.note, /引擎已接入/, 'bound=人话说明可执行');
  assert.match(partial.note, /引擎尚未接入/, 'partial=人话说明暂不拉起');
  assert.match(unbound.note, /未绑定/, 'unbound=无任何声明');

  const html = wfFlowNodesHtml(WF, bound);
  assert.match(html, /骨架落地说明节点缺席/, '骨架缺席显式注记仍在');
  assert.match(html, /节点可执行/, '段落与头部同源=bound');
  assert.doesNotMatch(html, /执行面未绑定/, '骨架缺席不再被读成未绑定');
  assert.equal(wfFlowNodesHtml(WF, bound), wfFlowNodesHtml(WF, wfExecState(WF, true)), '段落只取同源判定');
});

test('#21 EN 同人话：词典键保留但渲染后零裸配置项', () => {
  setLocale('en');
  try {
    const en = wfExecState(WF, true).note;
    const enPartial = wfExecState(WF, false).note;
    assert.doesNotMatch(en, /CORE_SYSTEM_CONNECTOPS_RUN/);
    assert.doesNotMatch(enPartial, /CORE_SYSTEM_CONNECTOPS_RUN/);
    assert.match(en, /engine hook is connected|engine is connected/i);
    assert.match(enPartial, /engine hook is not connected|engine is not connected/i);
  } finally { setLocale('zh'); }
});

test('#21 两处同源（源码锚）：detailScreen 仅一次判定，头部/段/空运行共用 execState', () => {
  const src = readFileSync(new URL('../src/screens/workflows.js', import.meta.url), 'utf8');
  const detail = src.slice(src.indexOf('function detailScreen'));
  assert.equal((detail.match(/wfExecState\(/g) || []).length, 1, '只判定一次，无第二处另推词形');
  assert.match(detail, /const execState = wfExecState\(wf, engineOn\)/);
  assert.match(detail, /chip\(humanWord\(execState\.state\)/, '头部徽标取同源状态（#288：出人话，不再裸 bound/unbound 枚举）');
  assert.match(detail, /wfFlowNodesHtml\(wf, execState\)/, '执行节点段取同源状态');
  assert.match(detail, /execState\.state === 'unbound' \? esc\(execState\.note\)/, '空运行说明取同源注记');
  assert.doesNotMatch(detail, /待接线/, '陈旧「落地 agent 待接线」词形退场');
});
