/* issue450-chat-exit.test.mjs —— #450 G3 会话三件套出口（纯函数直测）：
 * ① 详情页元数据位显式「复制会话链接」深链锚（#234 只在清单行有，本单补详情）；
 * ② VLM 自检卡只读投影 VerifyReport + 人工触发入口，本会话关联优先、缺席不冒充；
 * ③ 需求满足自分析逐条分满足/缺口，缺口一键转 issue 需 repo 锚，缺席不给假按钮。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { setLocale } from '../src/core/i18n.js';
import { sessionMetaHtml } from '../src/core/session-lifecycle.js';
import {
  normalizeVlmSelfCheck, vlmSelfCheckHtml, normalizeSatisfaction, satisfactionHtml,
} from '../src/screens/chat-exit450.js';

setLocale('zh');

const SID = 'session-450-g3';
const report = (name, run, extra = {}) => ({
  metadata: { name, scope: 'global', labels: {} },
  spec: { run, summary: '页面三处对齐', target: 'console' },
  ...extra,
});

test('#450 G3① 详情元数据给显式复制会话链接深链锚（id 整段编码）', () => {
  const html = sessionMetaHtml({ sessionId: SID });
  assert.match(html, /data-copy-link="session\/session-450-g3"/);
  assert.match(html, /复制会话链接/);
  // 原「复制 ID」锚保留（#135 判据不回退）
  assert.match(html, /data-cc-copy-id/);
  assert.equal(sessionMetaHtml({}), '');
});

test('#450 G3② VerifyReport 投影：报告只读深链 + 触发入口，缺席=诚实空态', () => {
  const m = normalizeVlmSelfCheck([report('verify-report-run12', 12)], SID);
  assert.equal(m.reports.length, 1);
  assert.equal(m.reports[0].href, '#/doc/VerifyReport/global/verify-report-run12');
  assert.equal(m.reports[0].linked, false, '无 session 锚不强认本会话产物');
  const html = vlmSelfCheckHtml(m, SID);
  assert.match(html, /data-chat-vlm-run="session-450-g3"/);
  assert.match(html, /发起页面自检/);
  assert.match(html, /data-go="#\/doc\/VerifyReport\/global\/verify-report-run12"/);
  const empty = vlmSelfCheckHtml(normalizeVlmSelfCheck([], SID), SID);
  assert.match(empty, /尚无自检报告/);
  assert.match(empty, /data-chat-vlm-run/); // 触发入口常在
});

test('#450 G3② 本会话关联的报告优先（labels 带 sessionId）', () => {
  const mine = report('verify-report-mine', 9, { metadata: { name: 'verify-report-mine', scope: 'global', labels: { session: SID } } });
  const m = normalizeVlmSelfCheck([report('verify-report-run30', 30), mine], SID);
  assert.equal(m.reports[0].name, 'verify-report-mine', '关联锚优先，不按 run 号压过');
  assert.equal(m.reports[0].linked, true);
});

test('#450 G3③ 需求自分析逐条分满足/缺口（用户回合=需求，后续非用户回合=满足）', () => {
  const turns = [
    { kind: 'user', text: '第一件需求' },
    { kind: 'agent', text: '已处理第一件' },
    { kind: 'user', text: '第二件需求未回应' },
  ];
  const m = normalizeSatisfaction(turns, SID, 'core_system_workservice');
  assert.equal(m.items.length, 2);
  assert.equal(m.items[0].state, 'satisfied');
  assert.equal(m.items[1].state, 'gap');
  assert.equal(m.gapCount, 1);
  const html = satisfactionHtml(m);
  assert.match(html, /data-chat-satisfaction="gap"/);
  assert.match(html, /data-chat-gap-issue="core_system_workservice"/);
  assert.match(html, /转 issue/);
  assert.match(html, /按会话回合比对，供人工复核/);
});

test('#450 G3③ 非终态/无仓库锚不渲染满足卡或假按钮', () => {
  assert.equal(satisfactionHtml({ present: false, items: [], gapCount: 0 }), '');
  const m = normalizeSatisfaction([{ kind: 'user', text: '缺口描述' }], SID, '');
  const html = satisfactionHtml(m);
  assert.match(html, /未标注仓库，转 issue 不可用/);
  assert.doesNotMatch(html, /data-chat-gap-issue/);
});

test('#450 G3③ 无用户回合=无需求可对照（诚实空态，不编造满足）', () => {
  const m = normalizeSatisfaction([{ kind: 'agent', text: '自说自话' }], SID, 'repo');
  assert.equal(m.items.length, 0);
  assert.equal(m.gapCount, 0);
  assert.match(satisfactionHtml(m), /本会话无用户回合/);
});
