/* draft-apply.js —— 同源多稿安全 Apply（req-proposal-discuss-and-reapply）：
 * 对话改稿 → 落草稿（anchor=来源意图）→ supersede 同 anchor 其余未终态稿 → fromDraft apply。
 * 目的：同一提案/对象的多份会话草稿重新提交时只有一个生效，旧稿显式 stale（不静默丢、不双落）。
 * 兼容旧后端：草稿写面缺席（405/503）时回退既有直写 apply（内容+rv），语义不劣化。
 * 纯调用编排零 DOM——对象工作台与 doc-chat 共用。 */

/** 取对象现 rv（失败回退 ref.rv/0——由后端乐观锁兜底，不冒充版本）。 */
async function currentRV(api, ref, fallback) {
  if (fallback != null) return Number(fallback) || 0;
  try {
    const face = await api.object(ref.kind, ref.scope || 'global', ref.name);
    if (face && face.ok && face.data && face.data.resourceVersion != null) {
      return Number(face.data.resourceVersion) || 0;
    }
  } catch { /* 降级：交给 apply 乐观锁 */ }
  return Number((ref && ref.rv) || 0) || 0;
}

/**
 * applyWithDraftSupersede(ctx, ref, content, opts) → api 判别联合 {ok,data}|{ok:false,status,error}
 * opts: {rv, anchor, fieldManager, reasonRef, summary, baseRV}
 * 流程：① saveDraft（同键 upsert，anchor 标来源）② supersede（keep=本稿）③ fromDraft apply。
 * 任一写面能力缺席（旧后端）=回退直写，只降级不静默冒充「已作废」。
 */
export async function applyWithDraftSupersede(ctx, ref, content, opts = {}) {
  const api = ctx && ctx.api;
  const o = ref || {};
  if (!api || typeof api.apply !== 'function') {
    return { ok: false, status: 0, error: '写通路未注入' };
  }
  const kind = String(o.kind || '');
  const scope = String(o.scope || 'global');
  const name = String(o.name || '');
  const id = kind + '/' + scope + '/' + name;
  const anchor = String(opts.anchor || id);
  const fieldManager = String(opts.fieldManager || 'console:obj-session');
  const reasonRef = String(opts.reasonRef || ('obj-session:' + name));
  const direct = async () => {
    const rv = await currentRV(api, { ...o, scope }, opts.rv);
    return api.apply({ kind, scope, name, resourceVersion: rv, content, fieldManager, reasonRef, designAck: !!opts.designAck });
  };
  if (typeof api.saveDraft !== 'function') return direct();
  const rv = await currentRV(api, { ...o, scope }, opts.rv);
  const staged = await api.saveDraft({
    kind, scope, name, content, fieldManager, reasonRef,
    summary: String(opts.summary || ''),
    anchor,
    baseResourceVersion: opts.baseRV != null ? Number(opts.baseRV) || 0 : rv,
  });
  // 草稿写面未开/旧代：回退直写（不把「后端不支持草稿」误报成 apply 失败）。
  if (!staged || !staged.ok) {
    if (staged && (staged.status === 405 || staged.status === 503 || staged.status === 404)) return direct();
    return staged || { ok: false, status: 0, error: '落草稿失败' };
  }
  if (typeof api.supersedeDrafts === 'function') {
    const sup = await api.supersedeDrafts({ anchor, keep: id, fieldManager, reasonRef });
    // supersede 能力缺席（旧后端）=交给 fromDraft 后端的自动互斥；其余失败不静默吞。
    if (sup && !sup.ok && ![404, 405, 503].includes(sup.status)) return sup;
  }
  return api.apply({ kind, scope, name, fromDraft: true, fieldManager, reasonRef, designAck: !!opts.designAck });
}
