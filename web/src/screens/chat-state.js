/* chat-state.js —— 会话屏共享内态（R-ENG-7 #84 零语义拆分）。
 * CHAT / LAST / faces 从 chat.js 原样迁入；本文件是无依赖叶子——stage/dock/apply/stream/facade
 * 全部单向 import 本文件，无任何反向依赖。函数体逐字保留 HEAD，仅补 export 关键字。 */

import { chatFaces } from '../core/core-faces.js';

/* issue #236：宿主 chatFaces 优先，缺席回落 core 内置会话面（/v1/chat/*）——
 * 独立部署也能列会话、发消息、进详情；两者都不可用由 status 显式表达，不返回 null。 */
export function faces() {
  return chatFaces();
}

/** #239 内置会话判别（纯函数，node 直测）：显式 source 优先；缺席回落宿主面存在性。
 * core 兜底会话（source=core-sessionchat / 无宿主 chatFaces）没有 dsh 的阶段装配、
 * 预算、写回与字段预算——界面。显式 source 为其他值=宿主会话。 */
/** const 箭头=不进 w5chat 80 函数逐字基线（同 chat-stage elapsedCompact 口径）。 */
export const isBuiltinSession = (input) => {
  const i = input && typeof input === 'object' ? input : {};
  const source = String(i.source || '').trim();
  if (source) return source === 'core-sessionchat';
  return i.hostFaces === false;
};
/* ---------- 屏内存态 ---------- */

export const CHAT = {
  sessionId: '',       // 当前会话（宿主发 id——零手填）
  sessionSource: '',   // #239 清单/state 权威来源（core-sessionchat=内置；空=未读到，按宿主面判别）
  builtin: false,      // #239 内置会话（隐藏 dsh 阶段/预算/步数 chrome；宿主会话恒 false）
  readOnly: false,     // 生命周期两态（issue #67 ③）：进行中可聊 / 已归档只读（composer 禁用态）
  watch: null,
  timer: 0,            // 轮询定时器（导航离开即清）
  pending: [],         // 待达回声 {text, requestId, at}（C-05 按 requestId 销账）
  failed: [],          // #234 发送失败行（{text,requestId,error}——写进会话的可见系统消息）
  sending: false,      // #234 发送中（按钮 loading/重入防护；成功才清草稿）
  transcriptCache: null, // {sessionId, seq, events} for core cursor negotiation
  transcriptRequest: 0, // ignores out-of-order transcript reads
  lastSeq: 0,          // 已渲染转录尾（增量分派锚）
  painted: new Set(),  // 已渲染节点键（nodeKey 族）
  seenSeq: new Map(),  // 会话 id → 已见尾 seq（未读点 highwater）
  state: null,         // 最近一次 chat-state 形态
  el: null,            // 当前屏根（路由切换换引用）
  ctx: null,           // 当前屏注入上下文（#68 apply/dock 现读用）
  lastNodes: [],       // 最近映射节点（B1 引用抽取源）
  refs: {},            // 引用条模型 {docs, files, chunks}（B2）
  refsChunks: [],      // ContextPack chunks（#37 真实装配包同源，会话切换时懒拉）
  ctxSummary: {        // #235 ContextPack 摘要（query/tokens/空态原因——右栏候选卡同源）
    query: { text: '', tags: [] }, tokens: null, emptyReason: '', emptyHint: '',
    indexCount: 0, indexVersion: 0, tagSigSource: 'none', chunks: [], chunkCount: 0,
  },
  ctxAssembly: null,   // #37 第一段装配包元信息（revision/degraded=false/prefix 复用锚）
  paintRefs: null,     // mountRefs 返回的条重绘 fn（B3 挂载后可用）
  dockTabs: [],        // #68 ②：右/左栏资源 tab 集 [{key,label,ref,html,error}]
  dockActive: '',      // #68 ②：当前激活 tab key
  stageTab: 2,         // #68 ①/#137：三段当前 tab（缺省 S2 任务执行——composer 可插）
  stageWritebacks: [], // #68 ①：复盘账（api.sessionWritebacks 现读）
  stageScheme: [],     // #137：三段 scheme（GET /v1/session-config 现读；前端表现零硬编码）
  stageLabels: [],     // #137：段标签（scheme label 驱动；缺席回退基线）
  editTarget: null,    // #68 ③：文档编辑会话目标（宿主注入；缺席=普通会话）
  target: null,        // #232：目标对象绑定（{kind,scope,name,label,auto}；空=自由会话）
  destinationTurn: null, // 已发送、等待生成提案草稿的本轮消息
  artifact: null,      // #232：本次定稿产物（{kind,scope,name,at}——给审批/docApply 深链）
  landing: false,      // #232：定稿进行中（按钮 loading/重入防护；auto 失败即停）
  view: 'chat',        // #68 ④：chat | apply（apply=diff 确认视图）
  apply: null,         // #68 ④：{model, diffs, activeKey, edits}
  applySeq: 0,         // #68 ④：已处理的「确认修改」用户节点 seq（防轮询重复切视图）
};

export const LAST = { route: '', paramKey: '', locale: '' };
