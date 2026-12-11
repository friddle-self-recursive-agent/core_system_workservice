/* session-lifecycle.js —— 会话生命周期 UX 单一权威（issue #67）：
 * 会话两态（进行中可聊 / 已归档只读可查）+ LLM 整理名（uuid 降级详情元数据，清单绝不裸示）——
 * 纯函数零 DOM 直测，chat.js 与 home.js 共用同一判别，防两屏词形漂移。 */

import { esc, trunc } from './format.js';
import { t as tr } from './i18n.js';
import { copyLinkBtn } from './trace.js'; // #450 G3①：详情页显式复制整条会话深链（#234 仅清单行有）

/** 裸 uuid 判别（允许 session- 前缀；大小写不敏感）。 */
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** 终态词表（宿主 state/status 字面；只认显式信号，无信号不猜=默认进行中，避免误锁活会话）。 */
const TERMINAL = new Set([
  'archived', 'archive', 'ended', 'end', 'done', 'finished', 'completed', 'complete',
  'closed', 'close', 'timeout', 'timed-out', 'stalled', 'aborted', 'terminated', 'terminal',
]);

/** isUuid：裸会话 uuid（去 session- 前缀后判）。 */
export function isUuid(v) {
  return UUID_RE.test(String(v == null ? '' : v).replace(/^session[-_]/i, ''));
}

/** 会话行名候选字段（issue #135）：宿主会话账本里 LLM 改名可能落在 title / name / label /
 *  summary / displayName / firstIntent 任一字段；字段名兼容收敛在此单一纯函数，各屏零改动。 */
const TITLE_FIELDS = ['title', 'name', 'label', 'summary', 'displayName'];
/** 首轮 user 意图字段（#135 期望①末位兜底）——是完整句子，取首句截断后再作面名。 */
const INTENT_FIELDS = ['firstIntent'];

/** sessionTitle：LLM 依首轮整理出的短名——按 title → name → label → summary → displayName →
 *  首轮意图（firstIntent，截断）优先级，取第一个「非空且非裸 uuid」的值（#135：原实现只认
 *  s.title，宿主改名落在别的字段=清单全兜底）；同时读宿主 projections.values 投影词形。
 *  裸 uuid 永不作面名（详情元数据仍可复制 ID）；全缺席=空串（调用方兜底「会话」）。 */
export function sessionTitle(s) {
  const r = s && typeof s === 'object' ? s : {};
  const proj = r.projections && typeof r.projections === 'object' ? r.projections : {};
  const vals = proj.values && typeof proj.values === 'object' ? proj.values : {};
  for (const src of [r, vals]) {
    for (const k of TITLE_FIELDS) {
      const v = src[k];
      if (v == null) continue;
      const t = String(v).trim();
      if (t && !isUuid(t)) return k === 'summary' ? firstSentence(t, 26) : t;
    }
    for (const k of INTENT_FIELDS) {
      const v = src[k];
      if (v == null) continue;
      const raw = String(v).trim();
      if (!raw || isUuid(raw)) continue; // 先判裸 uuid 再截断（否则截断后 isUuid 认不出）
      const t = firstSentence(raw, 26);
      if (t) return t;
    }
  }
  return '';
}

/** sessionLabel：清单行面名——LLM 名优先，缺席=「会话」（永不拿裸 uuid 当面）。 */
export function sessionLabel(s) {
  return sessionTitle(s) || tr('会话');
}

/** firstSentence：首句摘要——命中标点/换行即截，空白收敛为单空格，超长加省略号（纯函数）。
 * #124：清单行「LLM 标题 + 首句摘要」同源；无内容=空串（诚实，不编造摘要）。 */
export function firstSentence(raw, max = 60) {
  const s = String(raw == null ? '' : raw).trim();
  if (!s) return '';
  const cut = s.search(/[\n。！？!?]/);
  const head = (cut >= 0 ? s.slice(0, cut) : s).replace(/\s+/g, ' ').trim();
  if (!head) return '';
  const cap = Number(max) > 0 ? Number(max) : 60;
  return head.length > cap ? head.slice(0, cap - 1) + '…' : head;
}

/** sessionSummary：清单行首句摘要——显式 summary/preview 优先，缺席读宿主动作/末句消息。
 * 全部缺席=空串。 */
export function sessionSummary(s) {
  const r = s && typeof s === 'object' ? s : {};
  return firstSentence(r.summary || r.preview || r.lastAction || r.lastMessage || r.firstMessage || '', 48);
}

/** sessionRowTitle：清单行标题——LLM 整理名优先；缺席用宿主首句/任务名确定性兜底（零匿名行，
 * 刷新稳定——不随机不现编）；仍无信号才降级「会话 <id 后 6 位>」（#206：全叫「会话」无区分度；
 * 裸 uuid 绝不当面，只取末 6 位作区分词形）。 */
export function sessionRowTitle(s) {
  const own = sessionTitle(s);
  if (own) return own;
  const r = s && typeof s === 'object' ? s : {};
  const head = firstSentence(r.taskName || r.preview || r.lastAction || r.lastMessage || r.summary || '', 26);
  if (head) return head;
  const id = String((r.sessionId || r.id) || '').trim();
  return id ? sessionLabel(s) + ' ' + id.slice(-6) : sessionLabel(s);
}

/** sessionDeepLink：清单行深链（#/session/<id>——复制锚用；无 id=空串，不造死链）。 */
export function sessionDeepLink(s) {
  const id = String((s && (s.sessionId || s.id)) || '');
  return id ? '#/session/' + encodeURIComponent(id) : '';
}

/** isArchived：已归档（终态/超时）判别。显式 archived=true 或终态 state/status；无信号=false。 */
export function isArchived(s) {
  if (!s) return false;
  if (s.archived === true || s.archived === 'true') return true;
  const st = String(s.state || s.status || s.phase || '').trim().toLowerCase();
  return TERMINAL.has(st);
}

/** 死会话过期阈值（#206：侧车条目对应进程已退出且 updatedAt 超 24h=不展示）。 */
export const DEAD_SESSION_MS = 24 * 3600 * 1000;

/** 运行中判别：显式 running=true（宿主活动账/转录桥同字段；无信号=不臆测）。 */
export function isRunning(s) {
  return !!(s && typeof s === 'object' && s.running === true);
}

/** pruneDeadSessions：存量死条目清理（#206）——非运行中且 updatedAt 超 24h 的行退场；
 * 归档行保留在折叠组只读可查（archived 是显式终态，不是「忘了清理」）。纯函数 node 直测。 */
export function pruneDeadSessions(items, now = Date.now()) {
  const t = Number(now) || 0;
  return (Array.isArray(items) ? items : []).filter((s) => {
    if (!s || typeof s !== 'object') return false;
    if (isRunning(s) || isArchived(s)) return true;
    const at = Number(s.updatedAt) || 0;
    return !(at > 0 && t > 0 && t - at > DEAD_SESSION_MS);
  });
}

/** sessionListRows：会话清单清理与分组（#206 清单唯一口径，纯函数 node 直测）。
 * 死条目两类：无会话 id（点不开）、宿主显式声明 agentAvailable=false（进去也是死路）；
 * 同 id 重复（宿主多拍投影叠加——保留 updatedAt 最新一条）。排序=运行中置顶 + 最近
 * 活动倒序（#206），分 {active, archived}（归档行只读可查，不作默认选中）。 */
export function sessionListRows(items) {
  const seen = new Map();
  (Array.isArray(items) ? items : []).forEach((s) => {
    if (!s || typeof s !== 'object') return;
    const id = String(s.sessionId || s.id || '');
    if (!id) return;
    if (s.agentAvailable === false) return;
    const prev = seen.get(id);
    if (!prev || (Number(s.updatedAt) || 0) > (Number(prev.updatedAt) || 0)) seen.set(id, s);
  });
  const rows = Array.from(seen.values())
    .sort((a, b) => {
      const live = Number(isRunning(b)) - Number(isRunning(a));
      if (live) return live; // 运行中置顶（#206）
      return (Number(b.updatedAt) || 0) - (Number(a.updatedAt) || 0);
    });
  return { active: rows.filter((s) => !isArchived(s)), archived: rows.filter(isArchived) };
}

/** sessionMetaHtml：详情元数据小字（uuid 降级位 + 复制锚）——只在详情渲染，清单绝不出现。 */
export function sessionMetaHtml(s) {
  const id = String((s && (s.sessionId || s.id)) || '');
  if (!id) return '';
  return '<div class="chat-sess-meta mono" data-cc-meta-id="' + esc(id) + '">' +
    '<span class="chat-sess-meta-k">' + esc(tr('会话 ID')) + '</span>' +
    '<span class="chat-sess-meta-v">' + esc(trunc(id, 48)) + '</span>' +
    '<button type="button" class="chat-sess-copy" data-cc-copy-id title="' + esc(tr('复制会话 ID')) + '">' +
    esc(tr('复制')) + '</button>' +
    copyLinkBtn('session/' + encodeURIComponent(id), tr('复制会话链接'), 'btn btn-ghost sm copy-link chat-sess-link-copy') +
    '</div>';
}
