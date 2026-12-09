// issue374-external-link.test.mjs —— #374 gh-issue-trigger 父 run 的 issue 外链仓段机械单测：
//   ① timer 父 run involved=Repository/global/gh-issue-trigger#326（末段=workflow 名）——
//      外链仓名不得取末段；以关联账行内可信锚/服务端可信 repo 为准（core_system_workservice）；
//   ② 关联账无任何可信锚=不渲染外链（显式缺席，不猜仓零编造）；
//   ③ 子 run involved=Repository/global/core_system_workservice#n（真仓名词形）——直取不受影响。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { runIssueAnchorOf, wfNodeExternalArtifacts } from '../src/screens/wf-artifacts.js';
import { runRelationsGraphHtml } from '../src/screens/run-trace.js';

const PARENT_RUN = {
  run: 29708,
  workflow: 'gh-issue-trigger',
  involved: 'Repository/global/gh-issue-trigger#326',
  status: 'converged',
  subRuns: [{ run: 29709, itemKey: '326', status: 'converged' }],
  // run 视图注水后 run.relations 随体（服务端 trace 面）——父 run 落账 Repo=workflow 名词形。
  relations: { issues: [{ repo: 'gh-issue-trigger', number: 326, key: '326',
    involved: 'Repository/global/core_system_workservice#326' }] },
};

const CHILD_RUN = {
  run: 29709,
  workflow: 'gh-issue-fetch',
  involved: 'Repository/global/core_system_workservice#326',
  status: 'converged',
};

test('#374 子 run 真 Repository 锚直取仓名', () => {
  const a = runIssueAnchorOf(CHILD_RUN, null);
  assert.ok(a);
  assert.equal(a.repo, 'core_system_workservice');
  assert.equal(a.number, 326);
});

test('#374 父 run involved 末段=workflow 名不可信：关联账行内锚兜底', () => {
  const trace = {
    run: PARENT_RUN,
    relations: { issues: [{ repo: 'gh-issue-trigger', number: 326, key: '326',
      involved: 'Repository/global/core_system_workservice#326' }] },
  };
  const a = runIssueAnchorOf(PARENT_RUN, trace);
  assert.ok(a);
  assert.equal(a.repo, 'core_system_workservice');
  // 节点外链产物指向真仓（不再 404）
  const arts = wfNodeExternalArtifacts(PARENT_RUN, { op: 'feedback', name: 'issue-feedback' });
  assert.equal(arts.length, 1);
  assert.equal(arts[0].url, 'https://github.com/friddle-self-recursive-agent/core_system_workservice/issues/326');
});

test('#374 父 run 无任何可信仓名锚=不渲染外链（不猜仓）', () => {
  const bare = Object.assign({}, PARENT_RUN, { relations: undefined });
  const trace = {
    run: bare,
    relations: { issues: [{ repo: 'gh-issue-trigger', number: 326, key: '326' }] },
  };
  assert.equal(runIssueAnchorOf(bare, trace), null);
  assert.deepEqual(wfNodeExternalArtifacts(bare, { op: 'feedback', name: 'issue-feedback' }), []);
});

test('#374 关联图落账 Repo=workflow 名行不再产出 404 外链，锚可信时改指真仓', () => {
  const trace = {
    run: PARENT_RUN,
    relations: { issues: [{ repo: 'gh-issue-trigger', number: 326, key: '326',
      involved: 'Repository/global/core_system_workservice#326' }] },
  };
  const html = runRelationsGraphHtml(PARENT_RUN, trace, null, null);
  assert.ok(html.includes('core_system_workservice/issues/326'), '应指向真仓');
  assert.ok(!html.includes('/gh-issue-trigger/issues/'), '不得再产出 workflow 名仓段外链');
});

test('#374 关联图无锚=落账行保编号但无外链', () => {
  const bare = Object.assign({}, PARENT_RUN, { relations: undefined });
  const trace = {
    run: bare,
    relations: { issues: [{ repo: 'gh-issue-trigger', number: 326, key: '326' }] },
  };
  const html = runRelationsGraphHtml(PARENT_RUN, trace, null, null);
  assert.ok(!html.includes('href="https://github.com/'));
});
