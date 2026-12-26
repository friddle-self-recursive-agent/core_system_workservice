/* surface-view.js —— 界面展示的纯函数（无 DOM/xterm 依赖，node 直测）。 */
import { t as tr } from './i18n.js';
import { esc } from './format.js';

export function surfaceKindLabel(kind) {
  const labels = { terminal: '终端', web: '网页', screen: '屏幕', document: '文档', model: '3D 模型', link: '外部链接', custom: '界面' };
  return tr(labels[String(kind || '')] || '界面');
}

export function surfaceSummaryHtml(surface) {
  const s = surface && typeof surface === 'object' ? surface : {};
  const state = String(s.state || '');
  const trust = String(s.source && s.source.trustLevel || '');
  const dest = s.meta && s.meta.destination ? String(s.meta.destination) : '';
  const items = [
    '<span class="chip acc tiny">' + esc(surfaceKindLabel(s.kind)) + '</span>',
    '<span class="chip mute tiny">' + esc(state || tr('未知状态')) + '</span>',
    trust ? '<span class="chip mute tiny">' + esc(trust === 'external' ? tr('外部来源') : tr('受信来源')) + '</span>' : '',
    dest ? '<span class="small faint">' + esc(tr('目标域：')) + '<span class="mono">' + esc(dest) + '</span></span>' : '',
  ];
  return items.filter(Boolean).join(' ');
}

