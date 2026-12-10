/* issue213-gh-issue-display.test.mjs —— #213 console gh issue 展示视图机械判据：
 * ① 只消费 issue-display 规范化词形（八字段），不读 gh 私有字段（R-ENG-11）；
 * ② 列表/单条/空态/错误态纯函数（node 直测，零 DOM）；
 * ③ 路由/侧栏/API 三处接线在场；后端读面经 connectops-gh issue-display，回评 issue-comment
 *    且权限门 fail-closed（源码对账）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const root = new URL('../../', import.meta.url);
const read = (p) => readFileSync(new URL(p, root), 'utf8');
const stripComments = (s) => s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');

const {
  DEFAULT_ISSUE_REPO, issueRepoOf, normalizeIssue, issueStateClass,
  issueRoute, issueRowHtml, issuesListHtml, issueDetailHtml, issueErrorHtml,
} = await import(new URL('web/src/screens/issues.js', root));

const CONTRACT_KEYS = ['number', 'title', 'state', 'body', 'url', 'labels', 'author', 'updatedAt'];

test('#213 展示对象=接口八字段规范化（number/labels 容错，缺席不编造）', () => {
  const it = normalizeIssue({
    number: '213', title: 'gh-issue', state: 'open', body: '正文',
    url: 'https://github.com/a/b/issues/213', labels: ['bug', '', null], author: 'friddle',
    updatedAt: '2026-12-01T05:00:00Z', html_url: 'x', user: { login: 'y' },
  });
  assert.deepEqual(Object.keys(it).sort(), CONTRACT_KEYS.slice().sort(), '必须恰好是契约八字段');
  assert.equal(it.number, 213);
  assert.deepEqual(it.labels, ['bug'], '空标签剔除，不编造');
  assert.equal(it.title, 'gh-issue');
  assert.equal(it.url, 'https://github.com/a/b/issues/213');

  const empty = normalizeIssue(null);
  assert.equal(empty.number, 0);
  assert.equal(empty.title, '');
  assert.deepEqual(empty.labels, []);
  assert.equal(empty.author, '');
});

test('#213 repo/状态/路由词形', () => {
  assert.equal(issueRepoOf(''), DEFAULT_ISSUE_REPO);
  assert.equal(issueRepoOf('  acme/widgets  '), 'acme/widgets');
  assert.equal(issueStateClass('open'), 'ok');
  assert.equal(issueStateClass('closed'), 'mute');
  assert.equal(issueStateClass(''), 'warn');
  assert.equal(issueRoute('acme/widgets', 213), 'issues/acme%2Fwidgets/213');
  assert.equal(issueRoute('', 0), 'issues/' + encodeURIComponent(DEFAULT_ISSUE_REPO));
});

test('#213 列表行：规范化字段上屏 + 深链，零 gh 私有字段', () => {
  const html = issueRowHtml({
    number: 213, title: 'gh-issue 展示', state: 'open', body: '正文',
    url: 'https://github.com/a/b/issues/213', labels: ['bug'], author: 'friddle',
    updatedAt: '2026-12-01T05:00:00Z',
  }, 'acme/widgets');
  assert.ok(html.includes('#213'));
  assert.ok(html.includes('gh-issue 展示'));
  assert.ok(html.includes('friddle'));
  assert.ok(html.includes('bug'));
  assert.ok(html.includes('data-go="issues/acme%2Fwidgets/213"'), '行点击深链=规范化路由');
  assert.ok(!html.includes('html_url'));
  assert.ok(!html.includes('updated_at'));
});

test('#213 列表卡：计数/空态/错误态诚实', () => {
  const html = issuesListHtml({
    repo: 'acme/widgets', count: 2, source: 'connectops-gh/issue-display',
    issues: [
      { number: 1, title: '开', state: 'open', labels: [], updatedAt: '2026-12-01T05:00:00Z' },
      { number: 2, title: '关', state: 'closed', labels: [], updatedAt: '2026-12-01T04:00:00Z' },
    ],
  }, 'acme/widgets');
  assert.ok(html.includes('connectops-gh/issue-display'), '数据源必须显式');
  assert.ok(html.includes('open 1'));
  assert.ok(html.includes('closed 1'));

  const empty = issuesListHtml({ issues: [] }, 'acme/widgets');
  assert.ok(empty.includes('没有议题'), '空=诚实空态，不编造条目');

  const err = issueErrorHtml({ error: 'connectops-gh 未注册' }, 'acme/widgets');
  assert.ok(err.includes('议题数据暂不可读'));
  assert.ok(err.includes('connectops-gh 未注册'));
});

test('#213 单条详情：正文 markdown + GitHub 链接 + 空正文诚实', () => {
  const html = issueDetailHtml({
    number: 213, title: '详情', state: 'open', body: '**加粗**',
    url: 'https://github.com/a/b/issues/213', labels: ['bug'], author: 'friddle',
    updatedAt: '2026-12-01T05:00:00Z',
  }, 'acme/widgets');
  assert.ok(html.includes('#213'));
  assert.ok(html.includes('https://github.com/a/b/issues/213'));
  assert.ok(html.includes('在 GitHub 打开'));
  assert.ok(!html.includes('<script'), '正文不得直插原 HTML');

  const blank = issueDetailHtml({ number: 1, title: '空', body: '' }, 'acme/widgets');
  assert.ok(blank.includes('正文为空'), '空正文=诚实缺席');
  assert.ok(blank.includes('暂无 GitHub 链接'), '无 url 不编造链接');
});

test('#213 前端源：路由/侧栏/API 接线，且不读 gh 私有字段', () => {
  const main = read('web/src/main.js');
  assert.match(main, /\[['"]issues['"],\s*['"]议题['"]/, '侧栏议题入口在场');
  assert.match(main, /route\(['"]issues['"]/, 'issues 路由在场');
  assert.match(main, /route\(['"]issues\/:repo['"]/, '列表路由在场');
  assert.match(main, /route\(['"]issues\/:repo\/:number['"]/, '详情路由在场');

  const api = read('web/src/core/api.js');
  assert.match(api, /ghIssues:/);
  assert.match(api, /ghIssue:/);
  assert.match(api, /ghIssueComment:/);
  assert.match(api, /v1\/gh\/issues/);

  const screen = stripComments(read('web/src/screens/issues.js'));
  for (const privateKey of ['html_url', 'updated_at', 'user.login', 'user?.login']) {
    assert.ok(!screen.includes(privateKey), '展示面不得消费 gh 私有字段: ' + privateKey);
  }
  assert.match(screen, /api\.ghIssues\(/, '必须经后端 gh-issue 读面');
  assert.match(screen, /api\.ghIssueComment\(/, '回评必须经后端 issue-comment 面');
});

test('#213 后端源：issue-display 消费 + issue-comment 回写 + 权限门 fail-closed', () => {
  const face = read('internal/apiserver/ghissues_face.go');
  assert.match(face, /ghIssueDisplayOp\s*=\s*"issue-display"/);
  assert.match(face, /ghIssueCommentOp\s*=\s*"issue-comment"/);
  assert.match(face, /LookupOpsConnector\(ghIssueConnectorName\)/);
  assert.match(face, /permission\.ByRole/, '回评必须过权限门');
  assert.match(face, /connectOpsDomainPrefix\s*\+\s*ghIssueConnectorName/);
  assert.match(face, /StatusForbidden/);
  const repoRead = read('internal/apiserver/routes_read.go');
  // #458 起注册面带 options（挂 workflow 围栏收敛 resolver）——锚随签名演进，注册在册语义不变。
  assert.match(repoRead, /registerGHIssueRoutes\(mux, o\.perm, o\)/, '读面注册在册');
});
