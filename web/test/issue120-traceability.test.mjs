/* issue120-traceability.test.mjs —— #120 全站可追性验收：
 * ① 行级复制链接=完整深链（新标签打开恢复）；② 已批准提案落地进展两跳可达；
 * ③ 事件详情入口 + 对象 chip 过滤 + 聚合行可展开；④ #!/ 兜底首页 + 拼错路径给候选。
 * 全部纯函数/假 DOM 直测——零浏览器依赖。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { deepHash, shareUrl, copyLinkBtn, landingAnchorOf, pathSimilarity, routeCandidatesOf } from '../src/core/trace.js';
import { parseHash, createRouter } from '../src/core/router.js';
import { groupEventRows, eventRowsHtml, detailBodyHtml } from '../src/screens/events.js';
import { proposalActionHtml } from '../src/screens/misc.js';
import { taskRow } from '../src/screens/tasks.js';
import { sessionRowHtml } from '../src/screens/chat-stream.js';
import { setLocale } from '../src/core/i18n.js';

const src = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
setLocale('zh');

test('#120 ①深链：一行一复制链接，复制的是站点前缀 + #/路由（新标签可恢复）', () => {
  assert.equal(deepHash('event/evt-1'), '#/event/evt-1');
  assert.equal(deepHash('#/wf/demo/r/7'), '#/wf/demo/r/7');
  assert.equal(shareUrl('https://host/app/?x=1', 'task/scope%2Fname'), 'https://host/app/?x=1#/task/scope%2Fname');
  const btn = copyLinkBtn('event/evt-1');
  assert.match(btn, /data-copy-link="event\/evt-1"/);
  assert.match(btn, /aria-label="复制链接"/);
  assert.equal(copyLinkBtn(''), '', '无路由不画假按钮');
});

test('#120 ①接线：事件/任务/会话/运行/对象行都有复制链接，复制走捕获委托 + toast', () => {
  const evHtml = eventRowsHtml(groupEventRows([{ eventId: 'evt-1', type: 'Task/完成', involved: 'Task/global/x' }]));
  assert.match(evHtml, /data-copy-link="event\/evt-1"/);
  assert.match(taskRow({ scope: 's', name: 'n', spec: { title: 'T' } }), /data-copy-link="task\/s%2Fn"/);
  assert.match(sessionRowHtml({ sessionId: 'session-1', title: '整理名' }, '', new Map()), /data-copy-link="session\/session-1"/);
  const main = src('../src/main.js');
  assert.match(main, /addEventListener\('click'[\s\S]{0,2000}\},\s*true\)/, '捕获阶段先于行选择处理');
  assert.match(main, /navigator\.clipboard\.writeText\(url\)/, '写剪贴板=完整深链');
  assert.match(main, /toast\(tr\('链接已复制/, '成功有 toast');
  assert.match(main, /copyTextFallback/, '非安全上下文有兜底');
  assert.doesNotMatch(src('../src/screens/workflow-runs-ui.js'), /copyLinkBtn\(/);
  for (const f of ['objects.js', 'approvals.js']) {
    assert.match(src('../src/screens/' + f), /copyLinkBtn\(/, f + ' 行级链接在册');
  }
});

test('#120 ②提案落地：已批准卡从真实锚一跳到 run/产物对象/commit，缺席给诚实空态', () => {
  const run = proposalActionHtml({ name: 'p', status: 'approved', workflow: 'apply-workflow', run: 12 });
  assert.match(run, /落地进展/, '信息流不再断在「已批准」');
  assert.match(run, /data-go="wf\/apply-workflow\/r\/12"/);

  const doc = proposalActionHtml({ name: 'p', status: 'landed', landing: { target: 'doc', ref: 'DesignDoc/global/x' } });
  assert.match(doc, /data-go="obj\/DesignDoc\/global\/x"/);

  const commit = proposalActionHtml({ name: 'p', status: 'approved', landing: { target: 'doc', ref: 'https://github.com/org/repo/commit/abc' } });
  assert.match(commit, /href="https:\/\/github.com\/org\/repo\/commit\/abc"/, 'commit 外链直达');

  const none = proposalActionHtml({ name: 'p', status: 'approved' });
  assert.doesNotMatch(none, /已落地|未落地/, '状态交由提案卡片展示，动作区只显示可用链接');
  assert.doesNotMatch(none, /data-go=/, '锚缺席不画假链接');
  assert.doesNotMatch(none, /去审批/, '#89 终态零审批入口不回退');
  assert.deepEqual(landingAnchorOf(null), null);
});

test('#120 ③事件：详情按钮 + 对象 chip 过滤 + 聚合行可展开，详情正文链路不回退', () => {
  const rows = groupEventRows([
    { eventId: 'a', type: 'Escalate', level: 'error', involved: 'Workflow/global/w', dedupKey: 'escalate:Escalate:Workflow/global/w:hang', ts: '2026-11-29T09:00:00Z' },
    { eventId: 'b', type: 'Escalate', level: 'error', involved: 'Workflow/global/w', dedupKey: 'escalate:Escalate:Workflow/global/w:hang', ts: '2026-11-29T09:01:00Z' },
  ]);
  const html = eventRowsHtml(rows, Date.parse('2026-11-29T09:30:00Z'));
  assert.match(html, /<details class="ev-group"/, '×N 聚合行可展开');
  assert.equal((html.match(/data-event-detail=/g) || []).length, 2, '逐条有显式详情入口');
  assert.ok(html.includes('data-ev-filter="Workflow/global/w"'), '对象 chip 按对象过滤');
  assert.equal((html.match(/data-go="event\//g) || []).length, 2, '行深链不重复（既有契约不回退）');
  assert.match(detailBodyHtml({ type: 'Phase/变更', route: 'workflows/wf-a' }), /data-go="wf\/wf-a"/, '详情正文链路保留');
  const evSrc = src('../src/screens/events.js');
  assert.match(evSrc, /filter\.object/, '对象过滤确在列表过滤链');
});

test('#120 ④#!/ 裸 hash 落首页；拼错路径给相似候选，不给死胡同', () => {
  assert.deepEqual(parseHash('#!/'), []);
  assert.deepEqual(parseHash('#!'), []);
  assert.deepEqual(parseHash('#/events'), ['events']);
  const env = { view: { innerHTML: '' } };
  globalThis.location = { hash: '#!/' };
  const hits = [];
  createRouter({ defaultRoute: 'home' }).route('home', () => hits.push('home')).mount(env.view);
  assert.deepEqual(hits, ['home'], '裸 hashbang 不再落未知路径');
  assert.doesNotMatch(env.view.innerHTML, /未知路径/);

  globalThis.location = { hash: '#/evetns' };
  const view = { innerHTML: '' };
  const router = createRouter({ defaultRoute: 'home' });
  router.route('home', () => {}).route('events', () => {}).route('tasks', () => {}).mount(view);
  assert.match(view.innerHTML, /未知路径（evetns）/);
  assert.match(view.innerHTML, /data-go="events"/, '按相似度给候选出口');
  assert.match(view.innerHTML, /data-go="home"/, '回首页仍在');

  assert.ok(pathSimilarity('evetns', 'events') > pathSimilarity('evetns', 'tasks'));
  assert.deepEqual(routeCandidatesOf(['zzz'], ['home'], {}, {}), [], '无相似项不硬塞候选');
});
