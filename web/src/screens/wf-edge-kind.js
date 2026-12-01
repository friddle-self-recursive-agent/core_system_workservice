/* wf-edge-kind.js —— #108 边型判据单点（从 workflow-spec.js 抽出，零语义变化）。
 * 判据只做视觉分型——不回写 transitions / 引擎 / 声明。
 * 回边词（retry/onFailed/watch-fail）+ 层级倒退 → loop；汇聚词 → join；
 * 扇出词或 workflow 单元的出边 → fanout；entry: 词 → 入口；其余条件词 → judge。
 * #147 run 画布工作台与相位链图共用本判据，保证同一 run 的边型口径一致。 */

const WFG_LOOP_RE = /(retry|onfailed|watch-fail|loop|rework|rollback|回退|重试)/i;
const WFG_JOIN_RE = /(fanout-complete|fan-in|fanin|join|merge|converge|汇聚)/i;
const WFG_FANOUT_RE = /(fanout|fan-out|扇出|spawn)/i;
const WFG_JUDGE_YES = new Set(['worth_fixing', 'approvalgranted', 'approval', 'release', 'up', 'proposal', 'watch-ok', 'pass', 'yes', 'grant', 'accept', 'true', 'ok', 'fix', 'approve']);
const WFG_JUDGE_NO = new Set(['ignore', 'approvalrejected', 'reject', 'rejected', 'defer', 'close', 'blacklist', 'bind', 'escalate', 'no', 'false', 'deny', 'decline', 'skip']);

export function wfgEdgeKind(e, fromLevel, toLevel, srcUnit) {
  const w = String(e.on || 'advance').toLowerCase();
  if (WFG_LOOP_RE.test(w) || (toLevel <= fromLevel && w !== 'advance' && !w.startsWith('entry:'))) return { kind: 'loop', tone: '' };
  if (WFG_JOIN_RE.test(w)) return { kind: 'join', tone: '' };
  if (WFG_FANOUT_RE.test(w)) return { kind: 'fanout', tone: '' };
  if (w.startsWith('entry:')) return { kind: 'entry', tone: '' };
  if (w === 'advance') return { kind: srcUnit === 'workflow' ? 'fanout' : 'advance', tone: '' };
  if (WFG_JUDGE_YES.has(w)) return { kind: 'judge', tone: 'yes' };
  if (WFG_JUDGE_NO.has(w)) return { kind: 'judge', tone: 'no' };
  return { kind: 'judge', tone: 'neutral' };
}
