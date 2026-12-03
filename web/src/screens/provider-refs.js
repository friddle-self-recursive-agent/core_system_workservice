/* provider-refs.js —— Provider 对象的引用面板（#/obj/Provider/<scope>/<name>）。
 *
 * 2026-12-03 用户令：「core-console/#/obj/Provider/global/feishu 界面要展示 ref」。
 *
 * 之前 Provider 页只有「YAML 声明 / 相关草稿 / 设计追踪」三块，看不出**它被谁用、它引用了谁**——
 * 而 Provider 恰恰是「钥匙集合的索引」，引用关系是它最重要的一张脸。
 *
 * 本面板分两侧（都是**声明面**的只读投影，不猜运行期）：
 *   出边（本文引用）：auth.secret.source（密钥引用名，明文永不出现）、connector（ConnectorOps）、
 *                    spec.refs[]（显式声明的引用）；
 *   入边（谁引用本文）：在册对象里**已加载正文**中出现的引用词形——`Provider/<scope>/<name>`
 *                    显式键、或 provider 语境键（`provider: <name>` / `providers: [<name>]`）。
 *                    未加载正文的对象不参与扫描（面板里如实写这一句，不假装全量）。
 *
 * 零 DOM、零网络：纯函数，node 直测走这里；接线在 objects.js 的对象页。
 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chip } from '../render/chips.js';

/** 引用词形 → 可读词（密钥引用只出名字，规则 2：明文永不入库）。 */
export function outRefsOf(kind, content) {
  const text = String(content == null ? '' : content);
  const out = [];
  if (String(kind) !== 'Provider') return out;
  const grab = (re) => {
    const m = re.exec(text);
    return m ? String(m[1] || '').trim() : '';
  };
  // 行尾允许注释（YAML 里常写 `source: "secret:x"  # 说明`）——否则密钥引用会被漏掉。
  const secret = grab(/^\s*source:\s*["']?(secret:[^"'\s#]+)["']?\s*(?:#.*)?$/m);
  if (secret) out.push({ type: 'secret', label: tr('密钥引用'), value: secret, hint: tr('只出引用名，真实值在部署侧秘密存储') });
  const rotation = grab(/^\s*rotation:\s*["']?([^"'\s#]+)/m);
  if (rotation) out.push({ type: 'rotation', label: tr('轮换策略'), value: rotation, hint: '' });
  const connector = grab(/^\s*connector:\s*["']?([^"'\s#]+)/m);
  if (connector) out.push({ type: 'connector', label: tr('连接器（ConnectorOps）'), value: connector, hint: '' });
  // spec.refs: [a, b] 或 refs:\n  - a
  const inline = /^\s*refs:\s*\[([^\]]*)\]/m.exec(text);
  let refs = [];
  if (inline) {
    refs = inline[1].split(',').map((s) => s.trim().replace(/^["']|["']$/g, '')).filter(Boolean);
  } else {
    const block = /^\s*refs:\s*\n((?:\s*-\s*.+\n?)+)/m.exec(text);
    if (block) refs = block[1].split('\n').map((l) => l.replace(/^\s*-\s*/, '').trim()).filter(Boolean);
  }
  refs.forEach((r) => out.push({ type: 'ref', label: tr('声明的引用'), value: r, hint: '' }));
  return out;
}

/** 入边扫描：在给定对象集里找引用本 Provider 的（body 已加载才参与，未加载=跳过并计数）。 */
export function inRefsOf(self, objects, contentOf) {
  const s = self || {};
  const name = String(s.name || '').trim();
  const scope = String(s.scope || 'global').trim();
  if (!name) return { rows: [], scanned: 0, skipped: 0 };
  const key = 'Provider/' + scope + '/' + name;
  // provider 语境键：`provider: feishu` / `providers: [feishu]` / `- feishu`（列表项）
  const reKey = new RegExp('Provider/' + scope + '/' + name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '(?![\\w-])');
  const reProvider = new RegExp('^\\s*provider:\\s*["\']?' + name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '["\']?\\s*$', 'm');
  const reProviders = new RegExp('^\\s*providers:\\s*.*\\b' + name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '\\b', 'm');
  const reAgentDefault = new RegExp('^\\s*defaultProvider:\\s*["\']?' + name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '["\']?\\s*$', 'm');
  const rows = [];
  let scanned = 0, skipped = 0;
  const list = Array.isArray(objects) ? objects : [];
  for (const o of list) {
    if (!o) continue;
    if (String(o.kind) === String(s.kind || 'Provider') && String(o.name) === name && String(o.scope || 'global') === scope) continue; // 自己不算
    const body = contentOf ? contentOf(o) : '';
    if (!body) { skipped++; continue; }
    scanned++;
    let how = '';
    if (reKey.test(body)) how = tr('显式键');
    else if (reProvider.test(body) || reAgentDefault.test(body)) how = tr('provider 字段');
    else if (reProviders.test(body)) how = tr('providers 列表');
    if (!how) continue;
    rows.push({ kind: String(o.kind || ''), scope: String(o.scope || 'global'), name: String(o.name || ''), how });
  }
  // 确定性排序：先 kind 再 name
  rows.sort((a, b) => (a.kind === b.kind ? a.name.localeCompare(b.name) : a.kind.localeCompare(b.kind)));
  return { rows, scanned, skipped, key };
}

/** 面板 HTML（出边 + 入边；空态说人话，不假装「没人用」）。 */
export function providerRefsHtml(self, out, inbound) {
  const o = Array.isArray(out) ? out : [];
  const inb = (inbound && Array.isArray(inbound.rows)) ? inbound.rows : [];
  const skipped = (inbound && inbound.skipped) || 0;

  const outBody = o.length
    ? o.map((r) => '<div class="mini-row"><span class="mr-main"><span class="mr-sub small">' +
        '<span class="faint">' + esc(r.label) + '</span> <span class="mono">' + esc(r.value) + '</span>' +
        (r.hint ? ' <span class="small faint">' + esc(r.hint) + '</span>' : '') +
        '</span></span></div>').join('')
    : '<div class="small faint">' + esc(tr('这份 Provider 没有声明出边（无 secret 引用 / connector / refs）。')) + '</div>';

  const inBody = inb.length
    ? inb.map((r) => '<div class="mini-row"><span class="mr-main"><span class="mr-sub small">' +
        '<span class="mono">' + esc(r.kind + '/' + r.scope + '/' + r.name) + '</span> ' + chip(r.how, 'mute') +
        '</span></span></div>').join('')
    : '<div class="small faint">' + esc(tr('已扫描的正文里没有对象引用它。')) + '</div>';

  const scanNote = skipped > 0
    ? tr('入边按已加载正文扫描：已扫 ') + (inbound && inbound.scanned || 0) + tr(' 份，另有 ') + skipped + tr(' 份正文未加载未参与（不等于没引用）。')
    : tr('入边按已加载正文扫描：已扫 ') + (inbound && inbound.scanned || 0) + tr(' 份。');

  return '<section class="card" style="margin-bottom:12px" data-provider-refs>' +
    '<div class="card-h"><span class="h-title">' + esc(tr('引用（ref）')) + '</span>' +
    '<span class="h-right">' + chip(tr('出边 ') + o.length, o.length ? 'acc' : 'mute') + ' ' +
    chip(tr('入边 ') + inb.length, inb.length ? 'acc' : 'mute') + '</span></div>' +
    '<div class="card-b">' +
    '<div class="small faint" style="margin-bottom:4px">' + esc(tr('出边（本文引用）')) + '</div>' + outBody +
    '<div class="small faint" style="margin:10px 0 4px">' + esc(tr('入边（谁引用本文）')) + '</div>' + inBody +
    '<div class="small faint" style="margin-top:8px">' + esc(scanNote) + '</div>' +
    '</div></section>';
}
