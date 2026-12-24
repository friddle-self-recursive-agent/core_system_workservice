/* ref-detail.js —— #115 资源栏 ref 摘要 chip 的「点开看全文」承载面（浏览器侧）。
 * 窄栏只放一行 chip；完整细节走 htmlModal：结构化声明走 yamlToCards 字段卡，
 * 散文走 markdown；裸原文恒折叠可查。读取失败=诚实空态。
 * 纯展示层——Apply / 草稿 / 事件 / 权限链零改动。 */

import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { htmlModal } from './modal.js';
import { frontMetaOf, metaHeaderHtml } from '../render/meta-header.js';
import { renderMarkdown, splitFrontmatter, rawDisclosure, yamlToCards, loadYaml } from '../render/md.js';
import { mountSchemeViewPayloads, flattenSchemeFields } from './settings-scheme-view.js';
import { repoBranch, repoUrl } from '../render/chips.js';

/** ref → 弹窗标题 / 身份行。 */
export function refSummaryOf(ref) {
  const r = ref && typeof ref === 'object' ? ref : {};
  if (r.type === 'file' || r.path) return String(r.label || r.path || tr('文件'));
  return String(r.label || [r.kind || 'Doc', r.scope || 'global', r.name || ''].join('/'));
}

/** 完整细节正文（纯函数，node 可直测）：字段卡优先，散文 markdown，原文折叠。 */
export function refDetailHtml(content, ref) {
  const s = String(content == null ? '' : content);
  if (!s.trim()) return '<div class="chat-dock-empty">' + esc(tr('本文档暂无正文。')) + '</div>';
  const r = ref && typeof ref === 'object' ? ref : {};
  const ident = refSummaryOf(r);
  /* 声明对象（apiVersion YAML）→ scheme 展示组件（R-UX-17 版型单源——平铺字段卡退役）。
   * 纯函数返回数据属性载荷；挂载侧调 mountSchemeViewPayloads(root) 完成组件实例化。 */
  let decl = null;
  try {
    const v = loadYaml(s);
    if (v && typeof v === 'object' && (v.apiVersion || v.kind)) decl = v;
  } catch { /* 非 YAML=散文通道 */ }

  if (decl) {
    const payload = JSON.stringify({
      ref: [r.kind || decl.kind || 'Doc', r.scope || 'global', r.name || decl.metadata?.name || ''].join('/'),
      fields: flattenSchemeFields(decl),
      document: decl,
    });
    return '<div class="chat-dock-doc ref-detail">' +
      (ident ? '<div class="ref-detail-id mono small faint">' + esc(trunc(ident, 160)) + '</div>' : '') +
      metaHeaderHtml(frontMetaOf(s, r.kind, r.scope, r.name), {}) +
      '<div data-scheme-view-mount data-scheme-payload=\'' + payload.replace(/'/g, '&#39;') + '\'></div>' +
      rawDisclosure(tr('原文'), s) + '</div>';
  }

  const body = splitFrontmatter(s).body;
  const cards = yamlToCards(body || s);
  const main = cards
    ? '<div class="ref-detail-cards" data-md-cards="1">' + cards + '</div>'
    : '<div class="chat-md" data-cc-dock-md>' + renderMarkdown(body) + '</div>';
  return '<div class="chat-dock-doc ref-detail">' +
    (ident ? '<div class="ref-detail-id mono small faint">' + esc(trunc(ident, 160)) + '</div>' : '') +
    metaHeaderHtml(frontMetaOf(s, r.kind, r.scope, r.name), {}) +
    main + rawDisclosure(tr('原文'), s) + '</div>';
}

/* ---------- #257：代码路径 ref 的出口（不再「未在文档库中找到」死胡同） ----------
 * 现象：会话里 `connectors/magpie/install.go` 这类**代码路径** chip 点开，只查设计文档仓树，
 * 必然未命中 → 一句死胡同文案，零出口。代码文件本来就不在设计文档库：这里按后缀识别代码路径，
 * 命中即给「在代码仓打开」的直达 blob 链（URL 口径复用 chips.repoUrl，org/仓名单一真源）。
 * 纯函数（不读 window）——node 直测；浏览器侧由 codeRefHintHtml 拼装。 */

/** 代码后缀集：末段命中=代码文件（文档库不承载，走代码仓）。 */
const CODE_EXT = /\.(go|ts|tsx|js|jsx|mjs|cjs|py|rb|rs|java|kt|kts|sh|bash|zsh|sql|css|scss|html|htm|yml|yaml|toml|json|proto|lua|php|c|h|cc|cpp|hpp|cs|swift|dart)$/i;

/** looksLikeCodePath：代码文件路径判定（末段带代码后缀、无空白）。 */
export function looksLikeCodePath(path) {
  const s = String(path == null ? '' : path).trim();
  if (!s || /\s/.test(s)) return false;
  const last = s.split('/').pop() || '';
  return CODE_EXT.test(last);
}

/** codeReposOf：代码 ref 的仓候选（去重保序，≤4）。names=window.__CC.repoNames 注入面；
 * 缺省用公开仓家族；路径前缀只做**排序**偏好（不据此断言归属——候选页让人自己点）。 */
export function codeReposOf(path, names) {
  const list = (Array.isArray(names) && names.length)
    ? names.map((x) => String(x)).filter(Boolean)
    : ['core_system_workservice', 'core_system_dsh_plugin', 'core_system', 'core_system_instance', 'core_design'];
  const p = String(path == null ? '' : path);
  const pref = [
    [/^(connectors|internal|cmd|deploy|scripts|agents)\//, 'core_system_workservice'],
    [/^(plugin|test)\//, 'core_system_dsh_plugin'],
    [/^(design|rule|concepts|docs)\//, 'core_design'],
  ];
  let top = '';
  for (const pair of pref) { if (pair[0].test(p)) { top = pair[1]; break; } }
  const out = [];
  if (top && list.includes(top)) out.push(top);
  for (const r of list) if (!out.includes(r)) out.push(r);
  return out.slice(0, 4);
}

/** codeRefBlobUrl：仓内 blob 链（org/仓名口径经 chips.repoUrl；非法=空串不造外链）。
 * 走 pkg://<org>/<repo> 形态：已知仓名按默认 org 解析，注入的私有仓名也能落到同一 org，
 * 避免为此在前端再抄一份仓名单（真源只留 chips.REPO_NAMES + window.__CC.repoNames）。 */
export function codeRefBlobUrl(repo, path, org) {
  const r = String(repo == null ? '' : repo).trim();
  const p = String(path == null ? '' : path).replace(/^\/+/, '');
  if (!r || !p) return '';
  const base = repoUrl('pkg://' + String(org || 'friddle-self-recursive-agent') + '/' + r);
  if (!base) return '';
  return base + '/blob/' + repoBranch(r, org || 'friddle-self-recursive-agent') + '/' + p.split('/').map(encodeURIComponent).join('/');
}

/** codeRefTreeUrl：仓内目录树链（与 blob 同口径；文件所在目录，根文件=仓树根）。
 * 「查看所在目录」一跳用——不把用户从 blob 再丢回搜索。 */
export function codeRefTreeUrl(repo, path, org) {
  const r = String(repo == null ? '' : repo).trim();
  const segs = String(path == null ? '' : path).replace(/^\/+|\/+$/g, '').split('/').filter(Boolean);
  if (!r || !segs.length) return '';
  const base = repoUrl('pkg://' + String(org || 'friddle-self-recursive-agent') + '/' + r);
  if (!base) return '';
  const dir = segs.slice(0, -1).map(encodeURIComponent).join('/');
  return base + '/tree/' + repoBranch(r, org || 'friddle-self-recursive-agent') + (dir ? '/' + dir : '');
}

/** codeRefHintHtml：代码 ref 未命中文档库时的出口卡（纯函数，node 直测）。
 * 顶部标身份（候选仓@path）；出口：候选仓 blob 直达 / 查看所在目录 / 复制路径 /
 * 在 GitHub 搜同名文件——可点出口，不留「未在文档库中找到」死胡同。 */
export function codeRefHintHtml(path, names, org) {
  const p = String(path == null ? '' : path);
  const repos = codeReposOf(p, names);
  const top = repos[0] || '';
  const links = repos.map((repo) => {
    const url = codeRefBlobUrl(repo, p, org);
    if (!url) return '';
    return '<a class="btn btn-secondary sm" href="' + esc(url) + '" target="_blank" rel="noopener noreferrer">' +
      esc(tr('在 {repo} 打开').replace('{repo}', repo)) + '</a>';
  }).filter(Boolean).join(' ');
  const tree = top ? codeRefTreeUrl(top, p, org) : '';
  const search = 'https://github.com/search?type=code&q=' + encodeURIComponent('filename:' + (p.split('/').pop() || p));
  return '<div class="chat-modal-miss ref-code-miss">' +
    '<div class="ref-code-id"><span class="chip mute tiny">' + esc(tr('代码')) + '</span>' +
    '<span class="mono small">' + esc(top ? top + '@' + p : p) + '</span></div>' +
    '<div class="small faint">' + esc(tr('这是代码文件——不在设计文档库，文档库检索必然落空。去代码仓看：')) + '</div>' +
    '<div class="e-act ref-code-miss-act">' + (links || '') +
    (tree ? '<a class="btn btn-ghost sm" href="' + esc(tree) + '" target="_blank" rel="noopener noreferrer">' +
      esc(tr('查看所在目录')) + '</a>' : '') +
    '<button type="button" class="btn btn-ghost sm" data-cc-copy-path="' + esc(p) + '">' + esc(tr('复制路径')) + '</button>' +
    '<a class="btn btn-ghost sm" href="' + esc(search) + '" target="_blank" rel="noopener noreferrer">' +
    esc(tr('在 GitHub 搜同名文件')) + '</a></div></div>';
}

/** 现读：对象走 api.object，文件走 design-docs 白名单仓树按 path 匹配（未命中=诚实降级）。 */
async function fetchRefContent(api, ref) {
  if (!api) return { ok: false, note: tr('正文暂不可读。') };
  try {
    if (ref.type === 'file' || ref.path) {
      const tree = typeof api.designDocs === 'function' ? await api.designDocs() : null;
      const docs = tree && Array.isArray(tree.data && tree.data.docs) ? tree.data.docs
        : (tree && Array.isArray(tree.docs) ? tree.docs : []);
      const p = String(ref.path || '');
      const hit = docs.find((d) => d && d.path === p) ||
        docs.find((d) => d && d.path && (d.path.endsWith('/' + p) || p.endsWith('/' + d.path)));
      if (!hit) {
        /* #257：代码路径不进「文档库未命中」死胡同——改给代码仓出口（文档库本来不承载源码）。 */
        if (looksLikeCodePath(p)) return { ok: false, code: true, path: p };
        return { ok: false, note: tr('未在文档库中找到——来源请见对话原文。') };
      }
      const r = await api.designDoc(hit.repo, hit.path);
      const ok = r && (r.ok || r.status === 200);
      const content = ok && r.data && r.data.content != null ? String(r.data.content) : '';
      return ok ? { ok: true, content } : { ok: false, note: tr('文档直读失败（') + String((r && (r.error || r.status)) || tr('网络')) + tr('）') };
    }
    const r = await api.object(ref.kind || 'Doc', ref.scope || 'global', ref.name);
    const ok = r && (r.ok || r.status === 200);
    const content = ok && r.data && r.data.content != null ? String(r.data.content) : '';
    return ok ? { ok: true, content } : { ok: false, note: tr('对象直读失败（') + String((r && (r.error || r.status)) || tr('网络')) + tr('）') };
  } catch (e) {
    return { ok: false, note: tr('正文现读失败（') + String((e && e.message) || e) + tr('）') };
  }
}

/** 部署侧可注入仓名（window.__CC.repoNames——R-PUB：私有仓名不入公开仓；缺席=公开家族兜底）。 */
function injectedRepoNames() {
  if (typeof window === 'undefined' || !window.__CC) return null;
  const names = window.__CC.repoNames;
  return Array.isArray(names) && names.length ? names : null;
}

/** 部署侧可注入 org（window.__CC.repoOrg；缺席=公开 org）。 */
function injectedRepoOrg() {
  if (typeof window === 'undefined' || !window.__CC) return '';
  return String(window.__CC.repoOrg || '');
}

/** 复制路径按钮接线（#257 出口卡；headless 无 clipboard=诚实失败形态，不静默）。 */
function wireCopyPath(node) {
  if (!node || typeof node.querySelectorAll !== 'function') return;
  node.querySelectorAll('[data-cc-copy-path]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const v = btn.getAttribute('data-cc-copy-path') || '';
      try {
        await navigator.clipboard.writeText(v);
        btn.textContent = tr('已复制');
      } catch {
        btn.textContent = tr('复制失败——请手动选中');
      }
    });
  });
}

/** 打开细节弹窗：presetContent 在场=直接渲染（草稿正文已算好，免二次现读）；否则 api 现读。 */
export async function openRefDetail(ctx, ref, presetContent) {
  const r = ref && typeof ref === 'object' ? ref : {};
  const title = refSummaryOf(r) || tr('详情');
  const node = document.createElement('div');
  node.className = 'ref-detail-host';
  const holder = document.createElement('div'); // 关闭后归位位（零裸 DOM 残留）
  const preset = presetContent == null ? '' : String(presetContent);
  node.innerHTML = preset
    ? refDetailHtml(preset, r)
    : '<div class="small faint">' + esc(tr('现读中…')) + '</div>';
  mountSchemeViewPayloads(node);
  let closed = false;
  htmlModal({ title, wide: true, node, holder }).then(() => { closed = true; });
  if (preset) return;
  const got = await fetchRefContent((ctx && ctx.api) || null, r);
  if (closed) return; // 已关=丢弃过期注水
  node.innerHTML = got.ok
    ? refDetailHtml(got.content, r)
    : (got.code
      ? codeRefHintHtml(got.path, injectedRepoNames(), injectedRepoOrg())
      : '<div class="chat-modal-miss"><div class="mono small">' + esc(title) + '</div>' +
        '<div class="small faint">' + esc(got.note || '') + '</div></div>');
  mountSchemeViewPayloads(node);
  if (got.code) wireCopyPath(node); // #257：代码出口卡的复制路径接线
}
