import { btnGo } from '../ui/kit.js';
/* issues.js —— gh 议题展示视图（issue #213，2026-12-01 用户令「connectGhOps 支持 github
 * issue 的展示」）。
 *
 * 契约边界（R-ENG-11 解耦）：本屏只消费后端 /v1/gh/issues* 返回的 issue-display
 * 规范化形态 {number,title,state,body,url,labels,author,updatedAt}——不直连 gh CLI、
 * 不读 html_url/user.login/updated_at 等 gh 私有字段；换仓后端（GitLab 等）实现同一
 * Interface gh-issue 后，本屏零改。
 *
 * 数据通路：GET /v1/gh/issues（列表）/ GET /v1/gh/issues/{n}（单条）→
 * connectops-gh issue-display；评论 POST /v1/gh/issues/{n}/comments → issue-comment
 * （权限门在服务端 fail-closed；本屏不伪造成功）。
 *
 * 诚实空态：连接器/op 缺席=显式缺口文案（不显示假议题、不把失败渲染成空列表）；
 * 字段缺席=零值/「—」，不编造作者、时间、链接。 */

import { esc, trunc, relAge, fmtAbs, safeHref } from '../core/format.js';
import { chip, chipGo, emptyBox, screenHead, skeletonRows } from '../render/chips.js';
import { renderMarkdown } from '../render/md.js';
import { t as tr } from '../core/i18n.js';

/** 缺省议题仓（用户视角默认看工作服务仓自身；可在屏内切换 owner/repo）。 */
export const DEFAULT_ISSUE_REPO = 'friddle-self-recursive-agent/core_system_workservice';

/** repo 形态归一（去空白；空=缺省仓——路由层不把空段当合法仓名）。 */
export function issueRepoOf(raw) {
  const s = String(raw == null ? '' : raw).trim();
  return s || DEFAULT_ISSUE_REPO;
}

/** issue 展示对象归一（只认契约八字段；number 非数字=0，labels 非数组=空）。 */
export function normalizeIssue(raw) {
  const o = raw && typeof raw === 'object' ? raw : {};
  const n = Number(o.number);
  return {
    number: Number.isFinite(n) && n > 0 ? Math.trunc(n) : 0,
    title: String(o.title == null ? '' : o.title),
    state: String(o.state == null ? '' : o.state),
    body: String(o.body == null ? '' : o.body),
    url: String(o.url == null ? '' : o.url),
    labels: Array.isArray(o.labels) ? o.labels.map((x) => String(x == null ? '' : x)).filter(Boolean) : [],
    author: String(o.author == null ? '' : o.author),
    updatedAt: String(o.updatedAt == null ? '' : o.updatedAt),
  };
}

/** 状态色：open=ok / closed=mute / 其他=warn（形态不翻译，GitHub 原词展示）。 */
export function issueStateClass(state) {
  const s = String(state || '').toLowerCase();
  if (s === 'open') return 'ok';
  if (s === 'closed') return 'mute';
  return 'warn';
}

function issueStatusLabel(state) {
  if (state === 'open') return tr('开启');
  if (state === 'closed') return tr('已关闭');
  return state || tr('状态未知');
}

/** 议题路由（repo 整段编码——含 owner/repo 的斜杠不拆路由段）。 */
export function issueRoute(repo, number) {
  const r = issueRepoOf(repo);
  const n = Number(number);
  return 'issues/' + encodeURIComponent(r) + (Number.isFinite(n) && n > 0 ? '/' + Math.trunc(n) : '');
}

/** 列表行（#号/标题/状态/标签/作者/更新时间；缺席=—，零编造）。 */
export function issueRowHtml(issue, repo) {
  const it = normalizeIssue(issue);
  const go = issueRoute(repo, it.number);
  const title = it.title || tr('（标题缺失）');
  const labels = it.labels.length
    ? it.labels.map((l) => chip(l, 'mute')).join(' ')
    : '<span class="small faint">' + esc(tr('无标签')) + '</span>';
  const author = it.author ? esc(it.author) : '<span class="faint">' + esc(tr('作者未知')) + '</span>';
  const updated = it.updatedAt
    ? '<span class="small faint" title="' + esc(it.updatedAt) + '">' + esc(relAge(it.updatedAt) || it.updatedAt) + '</span>'
    : '<span class="small faint">' + esc(tr('更新时间未知')) + '</span>';
  return '<div class="mini-row clickable" data-gh-issue="' + esc(String(it.number || '')) + '" data-go="' + esc(go) + '">' +
    '<div class="mr-main"><div>' +
    '<span class="mono faint">#' + esc(String(it.number || '—')) + '</span> ' +
    '<b>' + esc(trunc(title, 120)) + '</b> ' +
    chip(issueStatusLabel(it.state), issueStateClass(it.state)) +
    '</div>' +
    '<div class="mr-sub small">' + labels + ' · ' + author + '</div></div>' +
    updated + '</div>';
}

/** 列表卡（payload={repo,count,issues,source}；空=诚实空态；读失败=错误卡）。 */
export function issuesListHtml(payload, repo) {
  const p = payload && typeof payload === 'object' ? payload : {};
  const rows = Array.isArray(p.issues) ? p.issues.map(normalizeIssue).filter((it) => it.number > 0) : [];
  const r = issueRepoOf(repo || p.repo);
  if (!rows.length) {
    return '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('议题列表')) + '</span>' +
      '<span class="h-right">' + chip(tr('0 条'), 'mute') + '</span></div><div class="card-b">' +
      emptyBox(tr('没有议题'), tr('该仓当前没有可展示的议题。')) +
      '</div></div>';
  }
  const open = rows.filter((it) => String(it.state).toLowerCase() === 'open').length;
  const closed = rows.filter((it) => String(it.state).toLowerCase() === 'closed').length;
  const other = rows.length - open - closed;
  const summary = chip(tr('共 ') + rows.length + tr(' 条'), 'acc') + ' ' +
    chip(tr('开启') + ' ' + open, open ? 'ok' : 'mute') + ' ' +
    chip(tr('已关闭') + ' ' + closed, 'mute') +
    (other ? ' ' + chip(tr('其他 ') + other, 'warn') : '');
  return '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('议题列表')) + '</span>' +
    '<span class="h-right">' + summary + '</span></div><div class="card-b" data-gh-list>' +
    rows.map((it) => issueRowHtml(it, r)).join('') + '</div>' +
    '<div class="card-b small faint kx-border-top-1px-solid-var-line">' +
    esc(tr('展示字段来自 gh 连接器（已规范化，不读取 GitHub 内部字段）。')) +
    (p.source ? ' <span class="mono faint">' + esc(p.source) + '</span>' : '') +
    '</div></div>';
}

/** 单条正文卡（markdown 经既有清洗管线；空正文=诚实缺席）。 */
export function issueDetailHtml(issue, repo) {
  const it = normalizeIssue(issue);
  const r = issueRepoOf(repo);
  const title = it.title || tr('（标题缺失）');
  const labels = it.labels.length
    ? it.labels.map((l) => chip(l, 'mute')).join(' ')
    : '<span class="small faint">' + esc(tr('无标签')) + '</span>';
  const href = safeHref(it.url);
  const link = href
    ? '<a class="lk" href="' + esc(href) + '" target="_blank" rel="noopener noreferrer">' + esc(tr('在 GitHub 打开')) + ' ↗</a>'
    : '<span class="small faint">' + esc(tr('暂无 GitHub 链接')) + '</span>';
  const body = it.body.trim()
    ? renderMarkdown(it.body)
    : '<div class="small faint">' + esc(tr('正文为空')) + '</div>';
  const updated = it.updatedAt && Number.isFinite(Date.parse(it.updatedAt))
    ? '<time datetime="' + esc(it.updatedAt) + '">' + esc(fmtAbs(it.updatedAt)) + '</time>'
    : esc(tr('更新时间未知'));
  return '<div class="card" data-gh-detail="' + esc(String(it.number || '')) + '">' +
    '<div class="card-h"><span class="h-title">' + chip('#' + String(it.number || '—'), 'mute') + ' ' +
    esc(title) + '</span><span class="h-right">' +
    chip(issueStatusLabel(it.state), issueStateClass(it.state)) + '</span></div>' +
    '<div class="card-b"><div class="small faint mb-2">' +
    esc(tr('作者 ')) + (it.author ? esc(it.author) : esc(tr('未知'))) + ' · ' +
    esc(tr('更新 ')) + updated + ' · ' + labels + ' · ' + link +
    '</div><div class="md">' + body + '</div></div></div>';
}

/** 读失败卡。 */
export function issueErrorHtml(res, repo, number) {
  const r = issueRepoOf(repo);
  const msg = String((res && (res.error || res.status)) || '');
  const description = tr('请检查仓库名称，或稍后重试。') + ' ' + r;
  return '<div class="card"><div class="card-b">' +
    emptyBox(tr('议题数据暂不可读'), description, chipGo(tr('重试'), issueRoute(r, number), 'acc')) +
    (msg ? '<details class="read-error-details"><summary>' + esc(tr('技术详情')) +
      '</summary><p>' + esc(msg) + '</p></details>' : '') + '</div></div>';
}

/** 屏壳（首屏骨架；repo 切换与刷新入口在屏头）。 */
export function issuesShellHtml(repo) {
  const r = issueRepoOf(repo);
  return '<div class="view-inner">' +
    screenHead(tr('议题'), tr('查看 GitHub 议题：标题、状态、标签、作者与更新时间；可进入详情回帖'),
      btnGo(tr('刷新'), issueRoute(r), { variant: 'secondary', title: tr('重新读取议题') })) +
    '<form class="card" data-gh-repo-form><div class="card-b row gap">' +
    '<label class="small" for="issue-repo">' + esc(tr('仓库')) + '</label>' +
    '<input class="inp" id="issue-repo" name="repo" value="' + esc(r) + '" placeholder="owner/repo">' +
    '<button class="btn btn-secondary sm" type="submit">' + esc(tr('加载')) + '</button>' +
    '</div></form>' +
    '<div data-gh-body>' + skeletonRows(4) + '</div></div>';
}

/** 单条屏壳（骨架 + 返回列表入口）。 */
export function issueDetailShellHtml(repo, number) {
  const r = issueRepoOf(repo);
  return '<div class="view-inner">' +
    screenHead(tr('议题详情'), tr('查看议题正文并回帖，评论会发到 GitHub'),
      btnGo(tr('全部议题'), issueRoute(r), { variant: 'ghost' }) + ' ' + chip(r, 'mute')) +
    '<div data-gh-body>' + skeletonRows(3) + '</div>' +
    '<div class="card" data-gh-comment-card hidden><div class="card-h"><span class="h-title">' + esc(tr('评论')) + '</span></div>' +
    '<div class="card-b"><form data-gh-comment>' +
    '<textarea class="inp w-100" name="body" rows="3" placeholder="' + esc(tr('写下评论（会发到 GitHub，发送后可在 GitHub 查看）')) + '"></textarea>' +
    '<div class="mt-2 d-flex gap-2 align-items-center">' +
    '<button class="btn btn-primary sm" type="submit">' + esc(tr('发表评论')) + '</button>' +
    '<span class="small faint" data-gh-comment-status></span></div>' +
    '</form></div></div></div>';
}

/** 评论提交主体（用户统一身份目录接入前的 console 本地信任口径；部署方可经
 * window.__CORE_CONSOLE_SUBJECT__ 覆盖。服务端仍按 ops/connectops-gh × call 校验）。 */
function consoleSubject() {
  if (typeof window !== 'undefined' && window.__CORE_CONSOLE_SUBJECT__ &&
      typeof window.__CORE_CONSOLE_SUBJECT__ === 'object') {
    return window.__CORE_CONSOLE_SUBJECT__;
  }
  return { user: 'console:operator', roles: ['global/admin'] };
}

/** 屏入口：列表（#/issues/:repo）与详情（#/issues/:repo/:number）。 */
export function render(el, ctx) {
  if (!el) return;
  const p = (ctx && ctx.params) || {};
  const repo = issueRepoOf(p.repo);
  const number = Number(p.number);
  const detail = Number.isFinite(number) && number > 0;
  el.innerHTML = detail ? issueDetailShellHtml(repo, number) : issuesShellHtml(repo);
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const body = el.querySelector ? el.querySelector('[data-gh-body]') : null;
  const api = ctx && ctx.api;

  // repo 切换（列表屏）：导航到 issues/<encoded repo>，刷新即现读。
  const repoForm = el.querySelector ? el.querySelector('[data-gh-repo-form]') : null;
  if (repoForm) {
    repoForm.addEventListener('submit', (ev) => {
      ev.preventDefault();
      const next = issueRepoOf(repoForm.querySelector('[name=repo]').value);
      ctx.go(issueRoute(next));
    });
  }

  if (!api || typeof api.ghIssues !== 'function') {
    if (body) body.innerHTML = issueErrorHtml({ error: tr('议题数据暂不可读') }, repo);
    return;
  }

  const paint = (html) => {
    if (typeof location !== 'undefined' && location.hash !== stamp) return; // 路由已切走=丢弃迟到注水
    if (el.isConnected === false) return;
    if (body) body.innerHTML = html;
  };

  if (!detail) {
    api.ghIssues(repo, 50).then((res) => {
      if (res && res.ok) paint(issuesListHtml(res.data, repo));
      else paint(issueErrorHtml(res, repo));
    }).catch((e) => paint(issueErrorHtml({ error: String((e && e.message) || e) }, repo)));
    return;
  }

  const commentCard = el.querySelector?.('[data-gh-comment-card]');
  api.ghIssue(repo, number).then((res) => {
    if (res?.ok && res.data?.issue) {
      paint(issueDetailHtml(res.data.issue, repo));
      if (commentCard) commentCard.hidden = false;
    } else paint(issueErrorHtml(res, repo, number));
  }).catch((e) => paint(issueErrorHtml({ error: String((e && e.message) || e) }, repo, number)));

  // 评论回写。
  const form = el.querySelector ? el.querySelector('[data-gh-comment]') : null;
  if (form) {
    const status = form.querySelector('[data-gh-comment-status]');
    form.addEventListener('submit', (ev) => {
      ev.preventDefault();
      const ta = form.querySelector('[name=body]');
      const text = String(ta && ta.value || '').trim();
      if (!text) {
        if (status) status.textContent = tr('评论正文不能为空');
        return;
      }
      if (typeof api.ghIssueComment !== 'function') {
        if (status) status.textContent = tr('评论功能暂不可用');
        return;
      }
      if (status) status.textContent = tr('发送中…');
      api.ghIssueComment(repo, number, text, consoleSubject()).then((res) => {
        if (res && res.ok) {
          if (ta) ta.value = '';
          if (status) status.textContent = tr('评论已发送，可在 GitHub 查看');
        } else if (status) {
          status.textContent = tr('发送失败：') + String((res && (res.error || res.status)) || '');
        }
      }).catch((e) => {
        if (status) status.textContent = tr('发送失败：') + String((e && e.message) || e);
      });
    });
  }
}
