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


/** parseScreenFrame：解析 Host 屏幕帧封装 [codec:1][width:4][height:4][image]（大端）。 */
export function parseScreenFrame(input) {
  const bytes = input instanceof Uint8Array ? input : new Uint8Array(input || 0);
  if (bytes.length < 9) return null;
  const codec = bytes[0];
  if (codec !== 1 && codec !== 2) return null;
  const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const width = dv.getUint32(1);
  const height = dv.getUint32(5);
  if (!width || !height || width > 100000 || height > 100000) return null;
  return { codec, mime: codec === 1 ? 'image/png' : 'image/jpeg', width, height, bytes: bytes.slice(9) };
}
