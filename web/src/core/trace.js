/* trace.js —— 全站可追性公共件（#120）：深链复制、未知路径候选、提案落地锚。
 * 纯函数 + 小 HTML 工厂零 DOM——node 单测可直测；点击装配在 main.js 根委托与各屏。
 * 纪律：拿不到的锚一律返回空/诚实空态，绝不编造看起来能点的假链接。 */

import { esc } from './format.js';
import { t as tr } from './i18n.js';

const enc = (s) => encodeURIComponent(String(s == null ? '' : s));

/** 深链 hash（入参是不带 #/ 的路由；已带前缀也容忍，只剥一次）。 */
export function deepHash(route) {
  return '#/' + String(route == null ? '' : route).replace(/^#!?\/?/, '').replace(/^\/+/, '');
}

/** 完整可分享 URL（base=origin+pathname+search；纯拼接）。 */
export function shareUrl(base, route) {
  return String(base || '') + deepHash(route);
}

/** 行级复制链接按钮：data-copy-link 由 main.js 捕获委托统一写剪贴板 + 提示。
 * 捕获阶段先于行选择/取消处理——按钮点击不误触发行导航。 */
export function copyLinkBtn(route, label = '复制链接', cls = 'btn btn-ghost sm copy-link') {
  const r = String(route == null ? '' : route).replace(/^#!?\/?/, '');
  if (!r) return '';
  // 2026-12-01 用户令「提交 gh 一个复制 icon，一般是组件右上角，不要写什么复制详情链接」：
  // 2026-12-01 用户令「提交 gh 一个复制 icon，一般是组件右上角，不要写什么复制详情链接」：
  // label 缺省='' 时紧凑图标位（title/aria 承载语义）；仅当调用方显式传文字才带标签。
  // #307 字形占位修正：原 ⧉（U+29C9）在部署机字体缺字=渲染成 tofu 方框占位——改用
  // 纯文字词形「复制链接」（零缺字风险；compact 位以小号 padding 保持不占宽）。
  const text = label == null ? '' : String(label);
  const onlyIcon = text === '' || text === '复制链接';
  const title = onlyIcon ? '复制链接' : text;
  const style = onlyIcon ? ' style="padding:2px 7px;line-height:1;font-size:12px"' : '';
  return '<button type="button" class="' + esc(cls) + '" data-copy-link="' + esc(r) + '"' + style +
    ' title="' + esc(title) + '" aria-label="' + esc(title) + '">' + esc(tr('复制链接')) +
    (onlyIcon ? '' : ' ' + esc(text)) + '</button>';
}

/** 短串编辑距离（>64 直接判远亲，路径候选不做长串比对）。 */
export function editDistance(a, b) {
  const x = String(a || ''), y = String(b || '');
  if (x === y) return 0;
  if (!x.length) return y.length;
  if (!y.length) return x.length;
  if (x.length > 64 || y.length > 64) return 64;
  let prev = Array.from({ length: y.length + 1 }, (_, i) => i);
  for (let i = 1; i <= x.length; i++) {
    const cur = [i];
    for (let j = 1; j <= y.length; j++) {
      cur[j] = Math.min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + (x[i - 1] === y[j - 1] ? 0 : 1));
    }
    prev = cur;
  }
  return prev[y.length];
}

/** 路径相似度 0..1：拼写相近 + 前缀命中加权（未知路径页按此排序候选）。 */
export function pathSimilarity(a, b) {
  const x = String(a || '').toLowerCase().replace(/[^a-z0-9]/g, '');
  const y = String(b || '').toLowerCase().replace(/[^a-z0-9]/g, '');
  if (!x || !y) return 0;
  const d = editDistance(x, y);
  const base = 1 - d / Math.max(x.length, y.length);
  const prefix = x.startsWith(y) || y.startsWith(x) ? 0.25 : 0;
  return Math.min(1, Math.max(0, base) + prefix);
}

/** 未知路径候选：从已注册 pattern 抽可点落点（带参数段→exits 映射清单页；
 * 全字面段→自身），按首段相似度取前 N；识别不出=空数组（不硬塞首页冒充候选）。 */
export function routeCandidatesOf(segs, patterns, exits = {}, labels = {}, limit = 5) {
  const q = String((segs && segs[0]) || '').toLowerCase();
  if (!q) return [];
  const seen = new Set();
  const out = [];
  for (const pat of (Array.isArray(patterns) ? patterns : [])) {
    const ps = String(pat || '').split('/');
    const first = ps[0];
    if (!first || first.charAt(0) === ':') continue;
    let go, label;
    if (ps.some((p) => p.charAt(0) === ':')) {
      const exit = exits[first];
      if (!exit) continue;
      go = exit.go;
      label = exit.label;
    } else {
      go = ps.join('/');
      label = labels[first] || go;
    }
    if (!go || seen.has(go)) continue;
    const score = pathSimilarity(q, first);
    if (score < 0.34) continue;
    seen.add(go);
    out.push({ go, label, score });
  }
  out.sort((a, b) => b.score - a.score || String(a.go).localeCompare(String(b.go)));
  return out.slice(0, limit);
}

const firstText = (...xs) => {
  for (const x of xs) {
    if (x == null || typeof x === 'object') continue;
    const s = String(x).trim().replace(/^"+|"+$/g, '');
    if (s) return s;
  }
  return '';
};

/** 提案落地锚（#101 ref 关联面复用）：只认真实字段——run 号、landing.ref、
 * appliedRef/commitRef/外链；命中=可点目标，全缺席=null（调用方出诚实空态）。
 * 返回 { target, external, kind }，kind 由调用方现译。 */
export function landingAnchorOf(p) {
  const o = p && typeof p === 'object' ? p : {};
  const landing = (o.landing && typeof o.landing === 'object') ? o.landing : ((o.spec && o.spec.landing) || {});
  const wf = firstText(o.workflow, o.wf, o.spec && o.spec.workflow, o.run && o.run.workflow);
  const no = firstText(o.runNo, o.runNumber, o.run, o.run && o.run.run, o.run && o.run.no);
  if (wf && no) return { target: 'wf/' + enc(wf) + '/r/' + enc(no), external: false, kind: '运行' };

  const refs = [
    landing.ref, o.landingRef, o.appliedRef, o.commitRef, o.runRef, o.ref, o.commit,
    o.applied && o.applied.ref, o.dispatch && o.dispatch.ref,
  ];
  for (const raw of refs) {
    const r = firstText(raw);
    if (!r) continue;
    if (/^https?:\/\//i.test(r)) return { target: r, external: true, kind: '提交' };
    const run = /^Workflow\/(?:[^/]+\/)*([^/]+)\/r\/([1-9]\d*)$/.exec(r);
    if (run) return { target: 'wf/' + enc(run[1]) + '/r/' + enc(run[2]), external: false, kind: '运行' };
    const m = /^([A-Za-z][A-Za-z0-9]*)\/([^/\s]+)\/([^/\s]+)$/.exec(r);
    if (m) {
      if (m[1] === 'Workflow') return { target: 'wf/' + enc(m[3]), external: false, kind: '运行' };
      const kind = m[1] === 'Task' ? '任务' : '文档';
      return { target: 'obj/' + enc(m[1]) + '/' + enc(m[2]) + '/' + enc(m[3]), external: false, kind };
    }
    if (String(landing.target || '').toLowerCase() === 'task' && r.includes('/')) {
      return { target: 'task/' + enc(r), external: false, kind: '任务' };
    }
    if (/^\d+$/.test(r) && wf) return { target: 'wf/' + enc(wf) + '/r/' + enc(r), external: false, kind: '运行' };
  }
  return null;
}
