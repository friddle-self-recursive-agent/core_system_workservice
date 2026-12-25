/* md.js —— markdown / 结构化字段卡渲染（marked + dompurify + js-yaml）。
 * 安全管线（R-UX-4 红线）：marked 输出必经 DOMPurify.sanitize（标签/属性白名单、
 * URI 白名单 http(s)+相对路径——javascript:/data: 通路封死）；运行环境无 DOM
 * （node 单测）=降级 minimalRender（先全转义再结构包装——安全由构造保证）。
 * yamlToCards：js-yaml 解析 → 字段卡 HTML（一切值 esc 后入卡、嵌套深度有界 ≤4、
 * 列表 chip 有界 ≤24）——语义移植旧 console-md.js（代码全部重写）。
 * 裸 YAML 转储恒为折叠次级（rawDisclosure——首屏禁裸转储）。
 * 2026-11-27 D11：代码块头横幅（语言标签|缺省「代码块」+复制+自动换行）——上游 ui-primitives
 * CodeBlock/CodeToolbar 形态；复制/换行走类名事件委托（chat.js 屏侧绑定），零 data:* 注入面。 */

import { marked } from 'marked';
import DOMPurify from 'dompurify';
import yaml from 'js-yaml';
import { isCollection, parseDocument } from 'yaml';
import { esc, safeHref, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

marked.setOptions({ gfm: true, breaks: true, async: false });

/* sanitize 白名单：文档面常用标签 + 安全属性；ALLOW_DATA_ATTR=false（零 data:* 注入面）。
 * D11：button/type 入白名单（代码块头横幅两钮——类名驱动，零属性参数）。 */
const PURIFY_CFG = {
  ALLOWED_TAGS: ['a', 'p', 'br', 'hr', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'ul', 'ol', 'li', 'figure', 'figcaption',
    'blockquote', 'pre', 'code', 'em', 'strong', 'del', 'table', 'thead', 'tbody', 'tr', 'th', 'td', 'span', 'img', 'button'],
  ALLOWED_ATTR: ['href', 'src', 'alt', 'title', 'type', 'class', 'target', 'rel'], // class 放行=组件形态（md-tbl/md-code-block/md-h…）不被剥——R-UX-17 渲染组件化前提
  ALLOW_DATA_ATTR: false,
  // URI 白名单沿用 DOMPurify 默认（http(s)/mailto/相对——javascript:/data: 默认已封）。
};

/** 运行环境是否有可用 sanitizer（浏览器=true；node 单测=false）。 */
export function purifySupported() {
  return !!(DOMPurify && DOMPurify.isSupported);
}

/** sanitize 出口（浏览器路径唯一 HTML 通道）。 */
export function sanitizeHtml(html) {
  if (!purifySupported()) return '';
  return DOMPurify.sanitize(String(html == null ? '' : html), PURIFY_CFG);
}

/* ---------- D11 代码块（纯函数——node 单测直测；marked renderer 与 minimalRender 共用） ---------- */

/** 围栏代码块 → 头横幅卡 HTML（语言标签缺省「代码块」+自动换行+复制；文本恒 esc）。 */
export function mdCodeBlock(text, lang) {
  const label = String(lang || '').trim() || tr('代码块');
  return '<div class="md-code-block wrap"><div class="md-code-head">' +
    '<span class="md-code-lang">' + esc(trunc(label, 24)) + '</span>' +
    '<span class="md-code-acts">' +
    '<button type="button" class="md-code-btn md-code-wrap">' + esc(tr('自动换行')) + '</button>' +
    '<button type="button" class="md-code-btn md-code-copy">' + esc(tr('复制')) + '</button>' +
    '</span></div>' +
    '<pre class="md-pre"><code>' + esc(String(text == null ? '' : text)) + '</code></pre></div>';
}

/** marked 15 renderer.code 覆写（token 形态 {text, lang}）。 */
marked.use({
  renderer: {
    code(tok) {
      const t = (tok && typeof tok === 'object') ? tok : { text: tok };
      return mdCodeBlock(t.text, t.lang);
    },
    /* 表格覆写（2026-12-17 用户裁决：转录表格必须走 md-tbl 组件——width:100% 跟随 parent，
     * 不再落 marked 默认裸 <table>（裸表窄缩不自适应，实测 95px/610px））。token 形态
     * {header:[{text}], rows:[[{text}]]}；文本经 inline(esc()) 转义，与手写表通道同口径。 */
    /* 链接（2026-12-17「页面打开」批）：外链=新开页（target=_blank，页面打开类型）；
     * 内部 #/ 路由走默认 a（data-go/同源跳转不受影响）。 */
    link(tok) {
      const href = String(tok.href || '');
      if (!/^https?:\/\//i.test(href)) return false;
      const text = this.parser ? this.parser.parseInline(tok.tokens || []) : esc(tok.text || href);
      return '<a href="' + esc(href) + '" target="_blank" rel="noopener noreferrer" class="md-link-ext">' +
        text + '<span class="md-link-ext-ico" aria-hidden="true">↗</span></a>';
    },
    /* 图片卡（2026-12-17：agent 界面截图展示类型）——![说明](src) → md-img-card
     * figure（img lazy + figcaption 说明；点击新开原图）。 */
    image(tok) {
      const href = String(tok.href || '');
      if (!href) return '';
      const alt = String(tok.text || '');
      return '<figure class="md-img-card"><a href="' + esc(href) + '" target="_blank" rel="noopener noreferrer">' +
        '<img src="' + esc(href) + '" alt="' + esc(alt) + '" loading="lazy"></a>' +
        (alt ? '<figcaption>' + esc(alt) + '</figcaption>' : '') + '</figure>';
    },
    table(tok) {
      const t = (tok && typeof tok === 'object') ? tok : { header: [], rows: [] };
      const heads = (t.header || []).map((c) => '<th>' + inline(esc(c.text == null ? '' : c.text)) + '</th>').join('');
      const rows = (t.rows || []).map((row) => '<tr>' + (row || []).map((c) => '<td>' + inline(esc(c.text == null ? '' : c.text)) + '</td>').join('') + '</tr>').join('');
      return '<table class="md-tbl"><thead><tr>' + heads + '</tr></thead><tbody>' + rows + '</tbody></table>';
    },
  },
});

/* ---------- 行内格式（minimalRender 用——输入恒为已转义文本，只做形态包装） ---------- */
function inline(s) {
  let out = String(s)
    .replace(/`([^`]+)`/g, '<code class="md-code">$1</code>')
    .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
    .replace(/(^|[^*])\*([^*\n]+)\*/g, '$1<em>$2</em>');
  out = out.replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, (m, text, href) => {
    const ok = safeHref(href); // 链接白名单——不过=整锚降级纯文本
    return ok ? '<a class="md-a" href="' + esc(ok) + '">' + text + '</a>' : text + ' <span class="mono faint small">(' + href + ')</span>';
  });
  return out;
}

/** 最小 markdown 渲染（纯转义构造安全——无 sanitizer 环境的降级路径）。
 * 语义移植旧 console-md：标题/围栏代码/引用/表格/列表(两层)/分隔线/行内格式。 */
export function minimalRender(src) {
  const lines = String(src == null ? '' : src).split(/\r?\n/);
  const out = [];
  const para = [];
  const flush = () => { if (para.length) { out.push('<p class="md-p">' + inline(esc(para.join(' '))) + '</p>'); para.length = 0; } };
  const isList = (l) => /^(\s*)([-*+]|\d+[.)])\s+/.test(l);
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    if (!line.trim()) { flush(); i += 1; continue; }
    if (/^\s*```/.test(line)) { // 围栏代码块（D11：头横幅卡——语言|缺省「代码块」+复制+换行）
      flush();
      const langM = /^\s*```(\S*)/.exec(line);
      const buf = [];
      i += 1;
      while (i < lines.length && !/^\s*```/.test(lines[i])) { buf.push(lines[i]); i += 1; }
      i += 1;
      out.push(mdCodeBlock(buf.join('\n'), langM ? langM[1] : ''));
      continue;
    }
    const h = /^(#{1,6})\s+(.*)$/.exec(line);
    if (h) {
      flush();
      const lv = Math.min(h[1].length, 6);
      out.push('<h' + lv + ' class="md-h md-h' + lv + '">' + inline(esc(h[2])) + '</h' + lv + '>');
      i += 1; continue;
    }
    if (/^\s*(-{3,}|\*{3,}|_{3,})\s*$/.test(line)) { flush(); out.push('<hr class="md-hr">'); i += 1; continue; }
    if (/^\s*>\s?/.test(line)) { // 引用块
      flush();
      const q = [];
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) { q.push(lines[i].replace(/^\s*>\s?/, '')); i += 1; }
      out.push('<blockquote class="md-quote">' + inline(esc(q.join(' '))) + '</blockquote>');
      continue;
    }
    if (/^\s*\|.+\|\s*$/.test(line) && i + 1 < lines.length && /^\s*\|[\s:|-]+\|\s*$/.test(lines[i + 1])) { // 表格
      flush();
      const heads = line.trim().replace(/^\||\|$/g, '').split('|').map((x) => x.trim());
      i += 2;
      const body = [];
      while (i < lines.length && /^\s*\|.+\|\s*$/.test(lines[i])) {
        body.push(lines[i].trim().replace(/^\||\|$/g, '').split('|').map((x) => x.trim()));
        i += 1;
      }
      out.push('<table class="md-tbl"><thead><tr>' + heads.map((x) => '<th>' + inline(esc(x)) + '</th>').join('') + '</tr></thead><tbody>' +
        body.map((row) => '<tr>' + heads.map((_, ci) => '<td>' + inline(esc(row[ci] == null ? '' : row[ci])) + '</td>').join('') + '</tr>').join('') + '</tbody></table>');
      continue;
    }
    if (isList(line)) { // 列表（两层嵌套缩进）
      flush();
      const items = [];
      while (i < lines.length && isList(lines[i])) {
        const m = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/.exec(lines[i]);
        items.push({ depth: m[1].length >= 2 ? 1 : 0, ord: /\d/.test(m[2]), text: m[3] });
        i += 1;
      }
      let html = '<' + (items[0].ord ? 'ol' : 'ul') + ' class="md-list md-list-root">';
      const stack = [{ tag: items[0].ord ? 'ol' : 'ul' }];
      let openLi = false;
      for (const it of items) {
        if (openLi) { html += '</li>'; openLi = false; }
        const want = it.ord ? 'ol' : 'ul';
        while (stack.length > it.depth + 1) html += '</' + stack.pop().tag + '>';
        if (stack.length === it.depth + 1 && stack[stack.length - 1].tag !== want) {
          html += '</' + stack.pop().tag + '><' + want + ' class="md-list">';
          stack.push({ tag: want });
        }
        while (stack.length < it.depth + 1) { html += '<' + want + ' class="md-list">'; stack.push({ tag: want }); }
        html += '<li class="md-li">' + inline(esc(it.text));
        openLi = true;
      }
      if (openLi) html += '</li>';
      while (stack.length) html += '</' + stack.pop().tag + '>';
      out.push('<div class="md-wrap">' + html + '</div>');
      continue;
    }
    para.push(line.trim());
    i += 1;
  }
  flush();
  return out.join('');
}

// Preview documents use the generated code toolbar after sanitizing Markdown.
// Preserve only its fixed classes, so source Markdown cannot apply console UI classes.
const CODE_BLOCK_CLASSES = new Set(['md-code-block', 'wrap', 'md-code-head', 'md-code-lang',
  'md-code-acts', 'md-code-btn', 'md-code-wrap', 'md-code-copy', 'md-pre']);

function sanitizeWithCodeBlocks(raw) {
  const body = DOMPurify.sanitize(raw, { ...PURIFY_CFG, ADD_TAGS: ['div'], ADD_ATTR: ['class'], RETURN_DOM: true });
  for (const el of body.querySelectorAll('[class]')) {
    const allowed = [...el.classList].filter((name) => CODE_BLOCK_CLASSES.has(name));
    if (allowed.length) el.className = allowed.join(' ');
    else el.removeAttribute('class');
  }
  return body.innerHTML;
}

/** markdown 渲染入口：浏览器=marked+DOMPurify；无 DOM 环境=minimalRender（同源降级）。 */
export function renderMarkdown(src, resolveRef, { codeBlocks = false } = {}) {
  const s = String(src == null ? '' : src);
  if (purifySupported()) {
    let raw = '';
    try {
      raw = marked.parse(s, resolveRef ? { walkTokens(token) {
        if (token.type === 'image' || token.type === 'link') {
          token.href = resolveRef(token.href, token.type);
        }
      } } : undefined);
    } catch { raw = ''; }
    const clean = codeBlocks ? sanitizeWithCodeBlocks(raw) : sanitizeHtml(raw);
    return clean || minimalRender(s); // 全滤空=降级纯转义（形态不丢）
  }
  return minimalRender(s);
}

/* ---------- 结构化字段卡（R-UX-2 只读态映射——scheme 控件的展示半边） ---------- */

/** js-yaml 解析（失败=null——调用方诚实降级，不装假卡）。 */
export function loadYaml(src) {
  try {
    const v = yaml.load(String(src == null ? '' : src), { json: true });
    return v && typeof v === 'object' ? v : null;
  } catch {
    return null;
  }
}

/** 常用字段人话释义。 */
const FIELD_GLOSS = {
  name: tr('名称'), scope: tr('作用域'), resourceVersion: tr('版本号'), goalRef: tr('目标文档'), descRef: tr('说明文档'),
  docs: tr('相关文档'), externalRefs: tr('外部依赖'), instances: tr('服务实例'), builtinServices: tr('内置服务'),
  agentRefs: tr('对话入口（Agent）'), phase: tr('运行状态'), observedGeneration: tr('已应用的版本'), labels: tr('标签'),
  mounts: tr('已挂载连接'), connectorOps: tr('已挂载连接'), provider: tr('凭据源'), session: tr('当前会话'),
  tags: tr('标签'), title: tr('标题'), dependsOn: tr('依赖'), agent: tr('负责'),
};

/** 值渲染：标量=esc 文本（链接白名单）；列表=逐项 chip（≤24）；映射=子卡递归（深度 ≤4）。 */
function cardVal(v, depth) {
  if (v == null) return '<span class="faint">—</span>';
  if (Array.isArray(v)) {
    if (!v.length) return tr('<span class="faint">（空）</span>');
    return '<div class="md-chips">' + v.slice(0, 24).map((x) => '<span class="chip mute small md-chip">' + cardVal(x, depth + 1) + '</span>').join('') +
      (v.length > 24 ? tr('<span class="faint small">…共 ') + v.length + tr(' 项</span>') : '') + '</div>';
  }
  if (typeof v === 'object') {
    if (depth >= 4) return tr('<span class="mono faint small">（嵌套结构见「YAML」）</span>');
    const keys = Object.keys(v);
    if (!keys.length) return tr('<span class="faint">（空）</span>');
    return '<div class="md-subcards">' + keys.map((k) =>
      '<div class="md-subcard"><div class="md-subcard-k">' + esc(k) + '</div><div class="md-subcard-v">' + cardVal(v[k], depth + 1) + '</div></div>'
    ).join('') + '</div>';
  }
  const s = String(v);
  if (/^(agent|system|session):/.test(s)) return '<span class="lk md-lk">' + esc(s) + '</span>';
  if (/^https?:\/\//i.test(s)) {
    const href = safeHref(s);
    return href ? '<a class="md-a" href="' + esc(href) + '">' + esc(trunc(s, 80)) + '</a>' : esc(trunc(s, 80));
  }
  // 2026-12-05 用户令：多行值保留分行（scheme 源里有换行，字段卡此前 esc+trunc 把整段压成一行）——
  // 含换行的标量放宽截断并逐行落 <br>；单行维持原 300 字截断
  if (s.includes('\n')) return esc(trunc(s, 4000)).replace(/\n/g, '<br>');


  return esc(trunc(s, 300));
}

function cardHtml(key, v, depth) {
  const g = FIELD_GLOSS[String(key)];
  return '<div class="md-card"><div class="md-card-k">' + esc(String(key)) +
    (g ? '<span class="md-gloss">' + esc(g) + '</span>' : '') +
    '</div><div class="md-card-v">' + cardVal(v, depth) + '</div></div>';
}

/** #143 短值行内视图：label: value 同行（短标量/短列表 chip 行；结构值=紧凑子卡）。 */
function inlineVal(v) {
  if (v == null || v === '') return '<span class="faint">—</span>';
  if (Array.isArray(v)) {
    if (!v.length) return tr('<span class="faint">（空）</span>');
    return v.slice(0, 12).map((x) => '<span class="chip mute small md-chip">' + esc(trunc(String(x == null ? '' : x), 40)) + '</span>').join(' ') +
      (v.length > 12 ? tr('<span class="faint small">…共 ') + v.length + tr(' 项</span>') : '');
  }
  if (typeof v === 'object') {
    const keys = Object.keys(v);
    if (!keys.length) return tr('<span class="faint">（空）</span>');
    return keys.map((k) => {
      const cv = v[k];
      const txt = cv == null || cv === '' ? '—' : (typeof cv === 'object' ? dumpYaml(cv).replace(/\s+/g, ' ').trim() : String(cv));
      return '<span class="md-inline-kv"><span class="md-inline-k">' + esc(k) + '</span>' +
        '<span class="md-inline-v mono">' + esc(trunc(txt, 80)) + '</span></span>';
    }).join(' ');
  }
  return '<span class="md-inline-v mono">' + esc(trunc(String(v), 120)) + '</span>';
}

/** #143 紧凑行卡：短值合并同行（label: value），零逐字段大卡拆行。 */
function inlineCardHtml(key, v) {
  const g = FIELD_GLOSS[String(key)];
  return '<div class="md-card md-card-inline"><div class="md-card-k">' + esc(String(key)) +
    (g ? '<span class="md-gloss">' + esc(g) + '</span>' : '') +
    '</div><div class="md-card-v">' + inlineVal(v) + '</div></div>';
}

/** YAML → 字段卡 HTML（解析失败/空=空串——调用方显式空态形态）。
 * opts.flat（#143 对象页详情弹窗）：紧凑行卡+子键轮平同行（metadata 一行 name+scope+rv）；
 * 默认形态不变（editor 正文辅助视图等调用点零影响）。 */
export function yamlToCards(src, opts) {
  const tree = loadYaml(src);
  if (!tree || !Object.keys(tree).length) return '';
  const keys = Object.keys(tree);
  if (opts && opts.flat) {
    // 轮平单键包裹（顶层仅 metadata → metadata.name 行卡直接叫 name，少一层重复标题）。
    const flat = keys.length === 1 && tree[keys[0]] && typeof tree[keys[0]] === 'object' &&
      !Array.isArray(tree[keys[0]]) ? tree[keys[0]] : tree;
    return Object.keys(flat).map((k) => inlineCardHtml(k, flat[k])).join('');
  }
  let src2 = tree;
  const drop = opts && Array.isArray(opts.dropKeys) ? new Set(opts.dropKeys) : null;
  if (drop) {
    src2 = {};
    Object.keys(tree).forEach((k) => {
      if (drop.has(k)) return;
      if (k === 'metadata' && tree[k] && typeof tree[k] === 'object' && !Array.isArray(tree[k])) {
        const m = { ...tree[k] };
        delete m.name; delete m.scope; delete m.resourceVersion;
        if (Object.keys(m).length) src2[k] = m;
        return;
      }
      src2[k] = tree[k];
    });
    if (!Object.keys(src2).length) return '';
  }
  return '<div class="md-cards">' + Object.keys(src2).map((k) => cardHtml(k, src2[k], 0)).join('') + '</div>';
}

/** 单节点分层渲染（递归，最大深度 5 防环）：标量=紧凑单行；对象/数组=折叠 <details>，summary 带项数/键值预览。 */
function layerNodeHtml(key, v, depth) {
  if (v == null || typeof v !== 'object') {
    return '<div class="md-layer-row"><span class="md-layer-k">' + esc(key) +
      '</span><span class="md-layer-v mono">' + esc(trunc(v == null ? 'null' : String(v), 120)) + '</span></div>';
  }
  if (Array.isArray(v)) {
    const preview = v.length === 0 ? '[]'
      : v.every((x) => x == null || typeof x !== 'object') ? trunc(v.map(String).join(', '), 80)
      : v.map((x) => (x && typeof x === 'object' ? (x.name || x.id || x.type || x.from || '') : '')).filter(Boolean).slice(0, 4).join(', ');
    const body = v.length === 0
      ? '<div class="small faint">[]</div>'
      : depth >= 4 || v.every((x) => x == null || typeof x !== 'object')
        ? '<pre class="mono md-layer-pre"><code>' + esc(yaml.dump(v, { lineWidth: 200, noRefs: true })) + '</code></pre>'
        : '<div class="md-layer-children">' + v.map((item, i) => {
            const label = (item && typeof item === 'object' && (item.name || item.title || item.id || item.from))
              ? '[' + i + '] ' + String(item.name || item.title || item.id || item.from)
              : '[' + i + ']';
            return layerNodeHtml(label, item, depth + 1);
          }).join('') + '</div>';
    return '<details class="md-layer" data-depth="' + depth + '"><summary><span class="md-layer-k">' + esc(key) +
      '</span> <span class="small faint">[' + v.length + ']' + (preview ? ' · ' + esc(trunc(preview, 72)) : '') +
      '</span></summary>' + body + '</details>';
  }
  const subKeys = Object.keys(v);
  const preview = subKeys.slice(0, 5).join(', ') + (subKeys.length > 5 ? ' …' : '');
  const body = subKeys.length === 0
    ? '<div class="small faint">{}</div>'
    : depth >= 4
      ? '<pre class="mono md-layer-pre"><code>' + esc(yaml.dump(v, { lineWidth: 200, noRefs: true })) + '</code></pre>'
      : '<div class="md-layer-children">' + subKeys.map((sk) => layerNodeHtml(sk, v[sk], depth + 1)).join('') + '</div>';
  return '<details class="md-layer" data-depth="' + depth + '"><summary><span class="md-layer-k">' + esc(key) +
    '</span> <span class="small faint">{' + subKeys.length + '}' + (preview ? ' · ' + esc(trunc(preview, 72)) : '') +
    '</span></summary>' + body + '</details>';
}

/** YAML → 分层展开视图（文字版全文默认置顶 + 一层层可展开压缩树）。
 * 信息密度优先：先给人读全文，再按需逐层 expand 钻取字段；替代低信息密度扁平卡片墙。 */
export function yamlLayeredHtml(src, opts) {
  const text = String(src == null ? '' : src);
  const tree = loadYaml(text);
  if (!tree || !Object.keys(tree).length) return text.trim() ? yamlTextView(text, tr('Scheme 文字版')) : '';
  const drop = opts && Array.isArray(opts.dropKeys) ? new Set(opts.dropKeys) : null;
  const topKeys = Object.keys(tree).filter((k) => !drop || !drop.has(k));
  const root = topKeys.length === 1 && tree[topKeys[0]] && typeof tree[topKeys[0]] === 'object' && !Array.isArray(tree[topKeys[0]])
    ? tree[topKeys[0]]
    : Object.fromEntries(topKeys.map((k) => [k, tree[k]]));
  const rootKeys = Object.keys(root);
  const layers = rootKeys.map((k) => layerNodeHtml(k, root[k], 0)).join('');
  return '<div class="md-layered">' + yamlTextView(text, tr('Scheme 文字版')) +
    (layers ? '<details class="md-layers"><summary>' + esc(tr('分层结构展开')) +
      ' <span class="small faint">(' + rootKeys.length + ' ' + esc(tr('项')) + ')</span></summary>' +
      '<div class="md-layer-tree">' + layers + '</div></details>' : '') + '</div>';
}

/** 折叠次级（裸原文恒折叠——首屏禁裸转储；内容 esc）。 */
export function rawDisclosure(title, content) {
  return '<details class="md-raw"><summary>' + esc(title || tr('原文')) + '</summary>' +
    '<pre class="mono md-raw-pre">' + esc(content == null ? '' : content) + '</pre></details>';
}

/* ---------- YAML 纯文本视图（2026-11-28 用户裁决：scheme 展示纯文本优先） ----------
 * 所有 scheme/对象(YAML) 的「看」默认=text-area 纯文本全文（信息密度优先——结构化视图
 * 只留编辑态）；markdown 散文不受影响（渲染即文本形态）。 */

// 只排版单行流式声明。用语法树保留引号、注释和大整数，编辑与保存仍使用原文。
function formatSchemeText(text) {
  const line = text.trim();
  if (/[\r\n]/.test(line) || !/[{\[]/.test(line)) return text;
  try {
    const doc = parseDocument(line, { intAsBigInt: true });
    if (doc.errors.length || !isCollection(doc.contents)) return text;
    return doc.toString({ collectionStyle: 'block', lineWidth: 0 }).trimEnd();
  } catch {
    return text;
  }
}

/** 只读等宽 textarea 全文视图（行数自适应 4..48 有界；全 esc——零原文直插）。
 * #143：首屏直接投影「共 N 行」——打开即知道 scheme 多长，滚动看全。 */
export function yamlTextView(content, title) {
  const s = formatSchemeText(String(content == null ? '' : content));
  const n = s ? s.split('\n').length : 0;
  const rows = Math.min(Math.max(n + 1, 4), 48);
  return (title ? '<div class="small faint mb-1" >' + esc(title) + '</div>' : '') +
    '<div class="doc-linecount small faint">' + esc(tr('共 ')) + n + esc(tr(' 行')) + '</div>' +
    '<textarea class="inp mono kit-md-edit" readonly rows="' + rows + '" spellcheck="false" ' +
    '>' + esc(s) + '</textarea>';
}

/** 值 → YAML 文本（kind 定义行等 JSON 结构纯文本化；js-yaml dump，失败=空串由调用方出诚实空态）。 */
export function dumpYaml(value) {
  if (value == null) return '';
  try {
    const s = yaml.dump(value, { lineWidth: 240, noRefs: true });
    return typeof s === 'string' ? s : '';
  } catch { return ''; }
}

/* ---------- frontmatter 拆分（2026-11-27 用户裁决） ----------
 * 文档 = frontmatter(YAML 属性) + markdown 正文。属性在库/metainfo 里，
 * 不是正文内容 → 只拆出不渲染的 fm，正文才走 renderMarkdown。
 * scheme 结构化 chips 渲染器已退役（§25/§26 裁决——scheme 看态=纯文本），
 * 此处不再提供 chips 出口。 */
export function splitFrontmatter(src) {
  const s = String(src == null ? '' : src);
  if (!s.startsWith('---')) return { fm: '', body: s };
  const end = s.indexOf('\n---', 3);
  if (end < 0) return { fm: '', body: s };
  return { fm: s.slice(4, end), body: s.slice(end + 4).replace(/^\n/, '') };
}
