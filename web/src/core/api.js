import { authGeneration, loginRoute } from './auth-navigation.js';
/* api.js —— REST 读/写面 fetch 封装（base 可配——dsh 宿主代理转发 cored 同形路径）。
 * 判别联合返回：{ok:true, data} | {ok:false, status, error}——调用方按 ok 分支渲染，
 * 读失败=显式降级形态（零 4xx 假装成功、不缓存失败态——下一轮自动重读）。
 * 端点契约（与并行后端 agent/web-backend-refactor 对接形态）：
 *   GET /v1/snapshot · GET /v1/stream(WS, ws.js) · GET /v1/events/{id} · GET /v1/loop/current
 *   以及既有只读 GET 面（objects/drafts/workflows/sessions/inbox/proposals/approvals/design-docs）
 *   与唯一写通路 POST /v1/apply、草稿 POST /v1/drafts。 */

/** 显式配置的主体（宿主注入 > 登录记忆）；缺席=空串。 */
export function explicitSubjectJson() {
  try {
    if (typeof window !== 'undefined' && window.__CORE_SUBJECT) {
      return JSON.stringify(window.__CORE_SUBJECT);
    }
    if (typeof localStorage !== 'undefined') {
      const raw = localStorage.getItem('cc.subject');
      if (raw) {
        const parsed = JSON.parse(raw);
        if (parsed && parsed.user) return JSON.stringify(parsed);
      }
    }
  } catch { /* 降级 */ }
  return '';
}

/** 单操作员缺省主体（单机自用路径；SSO 已配置时不再兜底——未登录=匿名交服务端拒绝）。 */
export function defaultSubjectJson() {
  return JSON.stringify({ user: 'console-operator', roles: ['global/admin'] });
}

/** 兼容既有调用：显式主体 > 单操作员缺省。 */
export function subjectHeaderJson() {
  return explicitSubjectJson() || defaultSubjectJson();
}

/* #254：SSO 是否已配置（/v1/auth/status 首帧注水）。已配置=未登录写面不落缺省操作员，
 * 交服务端会话主体/匿名判定（退出后写面 401/403 形态可见）。 */
let ssoConfigured = false;
export function setSSOConfigured(on) { ssoConfigured = on === true; }
export function isSSOConfigured() { return ssoConfigured; }

/* T-SEC-01：401（写面/秘密面 env-token 鉴权闸拒绝）统一形态处理——提示清晰 + 跳登录页
 * 带 next（登录后回原视图）。路径自豁免：登录态探测面（users/me、auth/status、authorizations）
 * 的 401 是「未登录」正常形态，不跳转（避免顶栏每次注水都把人拽到登录页）。 */
export function isAuthPath(p) {
  return /v1\/users\/me|v1\/auth\/|v1\/authorizations\//.test(String(p || ''));
}

/* #283：写面拒绝错误形态单点（node 直测）。403/405 空 body 不再裸传——形态自证原因：
 * 405=写面关断（--allow-apply 缺省只读）或宿主代理方法不允许；403=权限判定拒绝/只读
 * 会话无写权。服务端已给 error 形态时原样透传（不覆盖更具体的原因）。 */
export function writeDeniedWordOf(status, err) {
  const e = String(err || '').trim();
  if (e) return e;
  const s = Number(status) || 0;
  if (s === 403) return '写面被拒（403）——权限不足或只读会话无批准权，未执行任何更改';
  if (s === 405) return '写面未开启或方法不允许（405）——cored 缺 --allow-apply（缺省只读），未执行任何更改';
  return 'HTTP ' + s;
}
/* #307 401 形态二分（node 直测）：凭据在账（已登录/主体头在位）的 401=「权限不足」形态；
 * 无凭据的 401=「未登录」形态——不再把已登录却权限不足的人往登录页拽（死循环形态）。 */
export function unauthorizedWordOf(hasCredential, err, hint) {
  const e = String(err || '').trim();
  const h = String(hint || '');
  if (hasCredential) {
    return (e ? e + '——' : '') + '已登录凭据在账但仍被拒（401）——权限不足或只读会话，不是未登录';
  }
  return (e ? e + '（' + h + '）' : '未授权——需要登录（' + (h || '?token= 或 Bearer 头') + '）');
}

export function handleUnauthorized(path) {
  if (typeof location === 'undefined') return;
  if (String(location.hash || '').startsWith('#/login')) return; // 已在登录页=不重复跳
  if (explicitSubjectJson()) return; // #307 凭据在账的 401=权限不足——不弹登录页（形态自证）
  const here = String(location.hash || '').replace(/^#!?\/?/, '/');
  location.replace('#/' + loginRoute(here));
}

export function createApi(base = '', paths = {}) {
  const B = String(base || '').replace(/\/+$/, '');
  const enc = encodeURIComponent;
  /* 写通路词位（部署基路径注入——dsh 插件代理部署：apply/drafts 走宿主注入主体路由
   * /core-console/{apply,drafts}，不经只读代理前缀；直连同源部署=缺省 v1 词位）。 */
  const P = {
    apply: paths.apply || 'v1/apply',
    drafts: paths.drafts || 'v1/drafts',
  };

  /* #351 console 本地信任主体（与 events.js consoleSubject 同口径——直连部署批闸/点火
   * 写面的主体声明；插件代理部署由宿主注入，本形态被服务端忽略）。 */
  function consoleSubjectOf() {
    if (typeof window !== 'undefined' && window.__CORE_CONSOLE_SUBJECT__ &&
        typeof window.__CORE_CONSOLE_SUBJECT__ === 'object') return window.__CORE_CONSOLE_SUBJECT__;
    return { user: 'console:operator', roles: ['global/admin'] };
  }

  async function request(path, opts = {}) {
    /* `/`开头=绝对词位（部署注入的宿主路由，如 /core-console/apply）不拼 base；其余相对 B。 */
    const generation = authGeneration();
    const p = String(path);
    const url = p.startsWith('/') ? p : B + '/' + p.replace(/^\/+/, '');
    /* 超时护栏（2026-11-27）：后端 contextidx/慢装配可能让 fetch 永久 pending,
     * 页面卡在「注水中…」永远不恢复。默认 15s / 写 30s，可 opts.timeout 覆盖。 */
    const timeoutMs = opts.timeout != null ? Number(opts.timeout)
      : (opts.method && opts.method !== 'GET' ? 30000 : 15000);
    const ctl = (typeof AbortController !== 'undefined') ? new AbortController() : null;
    const signal = opts.signal;
    const leave = () => ctl?.abort();
    if (signal?.aborted) leave();
    else signal?.addEventListener('abort', leave, { once: true });
    const timer = ctl && timeoutMs > 0 ? setTimeout(() => ctl.abort(), timeoutMs) : null;
    try {
      const headers = {};
      if (opts.body !== undefined) headers['Content-Type'] = 'application/json';
      /* #307 凭据全局注入：主体头不再只跟写面——读面（approvals/objects/drafts…）同样携带。
       * 主体来源优先级：宿主注入 window.__CORE_SUBJECT > localStorage.cc.subject > 操作员缺省
       * （单操作员部署=console-operator + global/admin；多租户部署应由宿主注入）。
       * 会话凭据（usersys 票 / core_token cookie）由 fetch same-origin 自动携带——两头并行，
       * 服务端任一通道认账即放行（middleware_auth 三通道 + withSessionSubject）。 */
      {
        const subj = explicitSubjectJson() || (ssoConfigured ? '' : defaultSubjectJson());
        if (subj) headers['X-Core-Subject'] = subj;
      }
      Object.keys(opts.headers || {}).forEach((k) => { headers[k] = String(opts.headers[k]); });
      const res = await fetch(url, {
        method: opts.method || 'GET',
        headers: Object.keys(headers).length ? headers : undefined,
        body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
        credentials: 'same-origin',
        ...(opts.keepalive && new Blob([JSON.stringify(opts.body)]).size < 60000 ? {keepalive:true} : {}),
        signal: ctl ? ctl.signal : signal,
      });
      if (opts.pdf && res.ok) {
        if (res.headers.get('Content-Type')?.split(';')[0] !== 'application/pdf') return { ok: false, status: 502 };
        return { ok: true, data: await res.blob() };
      }
      const text = await res.text();
      let data = null;
      try { data = text ? JSON.parse(text) : null; } catch { data = { raw: text }; }
      if (!res.ok) {
        const err = data && (data.error || data.message);
        /* T-SEC-01：401=鉴权闸拒绝（写面/秘密面未携带有效 token/会话）——错误形态带 hint，
         * 且非探测面自动跳登录页带 next（登录后回原视图）。 */
        if (res.status === 401 && !isAuthPath(p)) {
          const cred = !!explicitSubjectJson();
          if (!cred && !opts.optional && generation === authGeneration()) handleUnauthorized(p);
          return { ok: false, status: 401, unauthorized: true,
            error: unauthorizedWordOf(cred, err, String((data && data.hint) || '')), data };
        }
        /* #255：失败也保留结构化回执（install 502 带 steps/rollback；403 带 code=write-disabled），
         * 页面按判别联合渲染，不再只剩一条错误串。既有调用方只读 ok/status/error，零行为翻转。 */
        /* #283：403/405 错误必须带原因形态——空 body/裸 'HTTP 403' 是「静默失败」的根
         * （2026-12-05 实测 POST /core-console/apply 403 空 body，卡片停留 submitted 无提示）。
         * 形态判定=writeDeniedWordOf 单点（审批屏只读呈现与新会话 405 共用同一映射）。 */
        return { ok: false, status: res.status, error: writeDeniedWordOf(res.status, err), data };
      }
      return { ok: true, data };
    } catch (e) {
      const aborted = ctl && ctl.signal.aborted;
      return { ok: false, status: 0,
        error: signal?.aborted ? '请求已取消' : aborted ? '请求超时（后端未在 ' + timeoutMs + 'ms 内响应，恢复后重进即现读）'
                       : String((e && e.message) || e) };
    } finally {
      if (timer) clearTimeout(timer);
      signal?.removeEventListener('abort', leave);
    }
  }

  return {
    request,
    /* ---------- 新契约端点 ---------- */
    snapshot: (query, opts) => request('v1/snapshot' + (query ? '?' + query : ''), opts),
    /* issue #394：产物消费面 adapter 层读面——能力矩阵与统一渲染出口。 */
    renderAdapters: () => request('v1/render/adapters'),
    renderObject: (kind, scope, name, params) => {
      const qs = params ? '?' + new URLSearchParams(params).toString() : '';
      return request('v1/render/' + encodeURIComponent(String(kind || '')) + '/' + encodeURIComponent(String(scope || 'global')) + '/' + encodeURIComponent(String(name || '')) + qs);
    },
    /* #107：构建注入的版本/commit 读面（缺席=injected:false / note=版本未注入，诚实降级）。 */
    version: () => request('v1/version'),
    /* #432 配置保存+自动重启通路：GET=重启前预读（runningRuns+supervised 形态，零副作用，
     * 二次确认弹窗数据源）；POST=admin 角色闸→落 on=config-restart 留痕→202 受理→优雅退出
     * （start-cored.sh 启动新进程；无 supervisor=409 诚实报「需手动启动」）。 */
    systemRestartPreview: () => request('v1/system/restart'),
    systemRestart: (reasonRef) =>
      request('v1/system/restart', { method: 'POST', body: { reasonRef: String(reasonRef || 'console:system-page') } }),
    // #392 服务实例现实面健康读面（声明×实例对账 + 桥活性 + 心跳新鲜窗口——deploy 视图健康探针）。
    innerDevOpsOverview: () => request('v1/inner-devops/overview'),
    serviceHealth: () => request('v1/service/health'),
    event: (id) => request('v1/events/' + enc(String(id == null ? '' : id))),
    loopCurrent: () => request('v1/loop/current'),
    /* ---------- 既有只读面 ---------- */
    /* R1（§19.2）：scope 恒显式（cored 形态「写入/读取需显式 scope」——global 亦不省，
     * 省略=400「scope 与 storage 模板不相容」噪声 15 条/页+正文恒注水中）。 */
    object: (kind, scope, name, { editor = false, signal } = {}) =>
      request('v1/objects/' + enc(kind) + '/' + enc(name) + '?scope=' + enc(scope || 'global') +
        (editor ? '&view=editor' : ''), { signal }),
    /* 反向关联读面（对象详情/任务详情）：正文引用它的文档 + 以它为 involved 的运行 +
     * 事件 + 以它为主体的审批判定。四组一次取回，页面不再拼三个面。 */
    related: (kind, scope, name) =>
      request('v1/objects/' + enc(kind) + '/' + enc(name) + '/related?scope=' + enc(scope || 'global')),
    /* #15 对象清单（REST 权威——切换器过滤/搜索的数据源；scope 恒显式，global 亦不省）。
     * #17 删除（DELETE /v1/objects/{kind}/{name}?scope=&expectRV=；乐观锁+主体头透传）。 */
    listObjects: (kind, scope, view = '') =>
      request('v1/objects/' + enc(kind) + '?scope=' + enc(scope || 'global') + (view ? '&view=' + enc(view) : '')),
    deleteObject: (kind, scope, name, expectRV = 0, opts = {}) => {
      const q = new URLSearchParams({ scope: String(scope || 'global') });
      const rv = Number(expectRV) || 0;
      if (rv > 0) q.set('expectRV', String(rv));
      if (opts.fieldManager) q.set('fieldManager', String(opts.fieldManager));
      if (opts.reasonRef) q.set('reasonRef', String(opts.reasonRef));
      return request('v1/objects/' + enc(kind) + '/' + enc(name) + '?' + q.toString(),
        { method: 'DELETE', headers: opts.headers });
    },
    kinds: () => request('v1/scheme/kinds'),
    drafts: () => request('v1/drafts'),
    draft: (kind, name, scope, { editor = false, signal } = {}) => {
      const query = new URLSearchParams();
      // A DesignDoc scope is the repository key, including the literal "global".
      if (scope && (kind === 'DesignDoc' || scope !== 'global')) query.set('scope', scope);
      if (editor) query.set('view', 'editor');
      return request('v1/drafts/' + enc(kind) + '/' + enc(name) + (query.size ? '?' + query : ''), { signal });
    },
    events: (limit = 200, params = {}) => {
      const q = new URLSearchParams({ limit: String(Number(limit) || 200) });
      Object.keys(params || {}).forEach((k) => {
        const v = params[k];
        if (v != null && v !== '') q.set(k, String(v)); // involved/type/level/since/until 六参透传（routes_events.go 同名形参）
      });
      return request('v1/events?' + q.toString());
    },
    systemObservations: system => request('v1/system/observations?system=' + encodeURIComponent(system)),
    systemFacets: () => request('v1/system-facets'),
    workflows: () => request('v1/workflows'),
    previewOneShot: (system, forkRun) => request('v1/workflows/one-shot?' +
      new URLSearchParams({ system, ...(forkRun ? { forkRun } : {}) })),
    submitOneShot: body => request('v1/workflows/one-shot', { method: 'POST', body }),
    /* 手动触发（后端 POST /v1/workflows/{name}/runs 已就绪）：body {eventType, involved, level, dedupKey}
     * （timer 型=空 body）；回执 {accepted, reason, run, workflow}，run=ManualRun。鉴权走既有
     * X-Core-Subject 写面头 + 同源会话 cookie；401/403/404 由调用方按判别联合渲染。 */
    triggerWorkflow: (name, payload) =>
      request('v1/workflows/' + enc(String(name == null ? '' : name)) + '/runs',
        { method: 'POST', body: (payload && typeof payload === 'object') ? payload : {} }),
    terminateRuns: (runs, reason) =>
      request('v1/workflows/runs/terminate', { method: 'POST', body: { runs, reason } }),
    /* 2026-12-02 用户令「B：真删」：真删某 workflow 的运行时历史投影（不可恢复）。 */
    purgeWorkflowHistory: (name) =>
      request('v1/workflows/' + enc(name) + '/history', { method: 'DELETE' }),
    workflowHistory: () => request('v1/workflows/runs/cleanup'),
    cleanupWorkflowHistory: targets => request('v1/workflows/runs/cleanup', { method: 'POST', body: { targets } }),
    /* 2026-12-02 用户令「运行时也可以删除」：真删单条运行记录（run 号=rt_run_records 主键）。
     * 在途 run 后端 409（执行中的投影不能删）——前端按终态判据置灰，人话由后端兜底。 */
    deleteRun: (run) =>
      request('v1/runs/' + enc(String(run)), { method: 'DELETE' }),
    // opt-46③：全量 /v1/workflows/runs 实测 118 MB / 23,786 条——浏览器吃不下，页面上就
    // 显示成「0 条运行记录」。改走 store 分页读面（默认最近 200 条），够看且秒回。
    // #338：store 默认瘦投影已开（重载荷键不出——详情走 workflowRunTrace 单 run 面）；
    // 新调用一律走 workflowRunsPage 下推形态，本形态仅为存量兼容保留。
    workflowRuns: (limit) => request('v1/workflows/runs?source=store&limit=' + (Number(limit) || 200)),
    // #313/#338：workflowRunsPage=下推形态（workflow/run/status 维服务端过滤 + 瘦投影 +
    // before 反向真分页）——列表/详情/按号现读一律下推，不再全库拉回前端自滤。
    workflowRunsPage: (opts) => {
      const o = opts || {};
      const q = new URLSearchParams({ source: 'store' });
      q.set('limit', String(Number(o.limit) || 50));
      if (o.view==='workspace') {
        q.delete('source');
        for (const key of ['view','scope','system','sort','page','showJudge']) if(o[key]) q.set(key,String(o[key]));
        for (const name of o.matchWorkflows||[]) q.append('matchWorkflow',name);
        for (const word of o.matchStatuses||[]) q.append('matchStatus',word);
      }
      if (o.workflow) q.set('workflow', String(o.workflow));
      if (Number(o.run) > 0) q.set('run', String(Number(o.run)));
      if (o.status) q.set('status', String(o.status));
      if (o.q) q.set('q', String(o.q)); // #393 搜索词下推（workflow 名/run 号/title/involved 服务端匹配）
      if (Number(o.before) > 0) q.set('before', String(Number(o.before)));
      if (Number(o.since) > 0) q.set('since', String(Number(o.since)));
      if (o.full) q.set('full', '1');
      return request('v1/workflows/runs?' + q.toString());
    },
    // #276 单 run 全留痕读/写面（触发溯源/节点产物/人工介入/原始会话/关联图/清理策略）。
    controlRun: (run, action, expectedStatus) =>
      request('v1/workflows/runs/' + enc(String(run)) + '/' + enc(action), { method: 'POST', body: { expectedStatus } }),
    approvalText: run => request('v1/workflows/runs/' + enc(String(run)) + '/trace?view=approval'),
    workflowRunTrace: (run, until) => request('v1/workflows/runs/' + enc(String(run)) + '/trace' +
      (until ? '?eventUntil=' + enc(until) : '')),
    // #339 人工重命名（右键「重命名」）——titleSource=manual 落盘（自动补名永不覆盖）。
    saveWorkflowDisplay: (name, body) => request('v1/workflows/' + enc(name) + '/display', { method:'POST', body }),
    workflowRunRename: (run, title, description) =>
      request('v1/workflows/runs/' + enc(String(run)) + '/title', { method: 'POST', body: { title: String(title || ''), description } }),
    submitRunIntervention: (run, payload) =>
      request('v1/workflows/runs/' + enc(String(run)) + '/interventions',
        { method: 'POST', body: (payload && typeof payload === 'object') ? payload : {} }),
    /* #278 人工介入控制写面：手动继续（skip=跳过等待按 advance 续行 / respawn=重派本节点
     * session）、修改下一步（计划项整项替换 / 节点入参替换）。全部动作经引擎落 history
     * on=manual-resume 行 + manual-* 介入点；审批闸挂起后端显式拒绝（走批准通路）。 */
    runManualResume: (run, payload) =>
      request('v1/workflows/runs/' + enc(String(run)) + '/manual-resume',
        { method: 'POST', body: (payload && typeof payload === 'object') ? payload : {} }),
    runNodeParams: (run, payload) =>
      request('v1/workflows/runs/' + enc(String(run)) + '/node-params',
        { method: 'POST', body: (payload && typeof payload === 'object') ? payload : {} }),
    runPlanItem: (run, payload) =>
      request('v1/workflows/runs/' + enc(String(run)) + '/plan-items',
        { method: 'POST', body: (payload && typeof payload === 'object') ? payload : {} }),
    // #148 执行期 service 启动投影（会话锚+宿主日志路径——run 详情抽屉按 run+node 现读）
    serviceSpawns: () => request('v1/workflows/service-spawns'),
    tasks: () => request('v1/tasks'),
    taskSessions: (taskIds) => request('/core-console/task-sessions?taskIds=' + encodeURIComponent(taskIds.join(','))),
    sessions: () => request('v1/sessions'),
    session: (id) => request('v1/sessions/' + enc(String(id == null ? '' : id))),
    /* 会话上下文契约面（G-14——routes_sessions.go：ContextPack 形态投影+编辑分叉）
     * #235：可选 q=最后一条用户消息文本（非空才带 ?q=；与 /v1/context/find 同一读面）。 */
    sessionContext: (id, q) => {
      const base = 'v1/sessions/' + enc(String(id == null ? '' : id)) + '/context';
      const text = q == null ? '' : String(q).trim();
      return request(text ? base + '?q=' + encodeURIComponent(text) : base);
    },
    saveSessionContext: (id, payload) =>
      request('v1/sessions/' + enc(String(id == null ? '' : id)) + '/context', { method: 'PUT', body: payload }),
    revertSessionContext: (id) =>
      request('v1/sessions/' + enc(String(id == null ? '' : id)) + '/context/revert', { method: 'POST' }),
    /* Agent Flow 控制面（session.md——routes_session_config.go：GET/PUT config + 回整账只读） */
    sessionConfig: () => request('v1/session-config'),
    /* #137：scope 生效三段 scheme（builtin 基线 + scope 增量覆盖；空 scope=基线）。 */
    sessionScheme: (scope = '') => request('v1/session-scheme' + (scope ? '?scope=' + encodeURIComponent(String(scope)) : '')),
    saveSessionConfig: (payload) => request('v1/session-config', { method: 'PUT', body: payload }),
    sessionWritebacks: (n = 5) => request('v1/session-config/writebacks?n=' + Number(n)),
    /* #254 用户系统 / SSO 登录态：me=当前主体（未登录 401）；login-url=authentik 跳转地址；
     * logout=清会话票并给 end-session URL（服务端写现有 usersys 会话账）。 */
    usersMe: () => request('v1/users/me'),
    authStatus: () => request('v1/auth/status'),
    usersLogin: (user, cred) => request('v1/users/login', { method: 'POST', body: { user: String(user || ''), cred: String(cred || '') } }),
    /* T-SEC-01：builtin env-token 登录——GET 带 ?token= 命中即由服务端 Set-Cookie（HttpOnly，
     * 前端不落盘 token）。回执 200 不代表 token 正确（status 面读开），调用方再 probe 一次
     * 写面口径（secretsProbe）判 401 与否。 */
    authTokenVerify: (tok) => request('v1/auth/status?token=' + enc(String(tok || ''))),
    concepts: signal => request('v1/concepts', { signal, timeout: 90000 }),
    lifecycle: body => request('v1/system/lifecycle', { method: 'POST', body, timeout: 180000 }),
    reportLaunchFailure: body => request('v1/system/lifecycle/worker-failure', { method: 'POST', body }),
    advanceChange: body => request('v1/system/lifecycle/advance', { method: 'POST', body, timeout: 180000 }),
    modelProfiles: () => request('v1/model-providers'),
    providerTree: () => request('v1/provider-tree'),
    connectorProviders: name => request('v1/connector-providers/' + encodeURIComponent(name)),
    providerHealth: (scope, name, body) => request('v1/provider-health/' +
      encodeURIComponent(scope) + '/' + encodeURIComponent(name),
      body ? { method: 'POST', body, timeout: 35000 } : {}),
    refreshProviderSubscription: name => request('v1/connectops-mihomo/ensure', { method: 'POST', body: { name }, timeout: 225000 }),
    secretsProbe: () => request('v1/secrets'),
    /* 同 workflow 首次授权记忆（T-SEC-01）：check/grant/revoke——rv 漂移自动 stale。 */
    authCheck: (payload) => request('v1/authorizations/check', { method: 'POST', body: { ...(payload || {}) } }),
    authGrant: (payload) => request('v1/authorizations/grant', { method: 'POST', body: { ...(payload || {}) } }),
    authRevoke: (payload) => request('v1/authorizations/revoke', { method: 'DELETE', body: { ...(payload || {}) } }),
    /* #515 授权账读面（GET /v1/authorizations）——已决记录「授权」类数据源（含 session 溯源）。 */
    authorizations: () => request('v1/authorizations'),
    authLoginUrl: (redirectAfter) =>
      request('v1/auth/login-url?format=json' + (redirectAfter ? '&redirectAfter=' + enc(String(redirectAfter)) : '')),
    authLogout: signal => request('v1/auth/logout', { method: 'POST', timeout: 2200, signal, keepalive: true }),
    inbox: () => request('v1/inbox'),
    proposals: (history = false) => request('v1/proposals' + (history ? '?history=true' : '')),
    proposalsPage: ({ limit = 25, cursor = '', q = '', status = '', scope = '', system, tag, category, source } = {}, opts) => {
      const params = new URLSearchParams({ limit: String(limit), history: 'true' });
      for (const [key, value] of Object.entries({ cursor, q, status, scope, system, tag, category, source })) {
        if (value) params.set(key, value);
      }
      return request('v1/proposals?' + params, opts);
    },
    proposal: (name, scope = '', opts) => {
      const params = new URLSearchParams({ history: 'true' });
      if (scope) params.set('scope', scope);
      return request('v1/proposals/' + enc(name) + '?' + params, opts);
    },
    /* #180 已决记录读面：limit/offset 翻页 + decision 状态过滤（''=全部）。 */
    approvals: (limit = 20, params = {}) => {
      const q = new URLSearchParams({ limit: String(Number(limit) || 20) });
      const pr = params || {};
      if (Number(pr.offset) > 0) q.set('offset', String(Number(pr.offset)));
      if (pr.system) q.set('system', pr.system);
      if (pr.q) q.set('q', pr.q);
      if (pr.decision) q.set('decision', String(pr.decision));
      if (pr.obj) q.set('obj', String(pr.obj));
      if (pr.by) q.set('by', String(pr.by));
      return request('v1/approvals?' + q.toString());
    },
    /* #213 gh 议题展示读面：列表/单条走 issue-display 规范化形态（后端投影，不直连 gh）；
     * 回帖 POST 走 issue-comment（服务端 ops/connectops-gh × call 权限门 fail-closed）。 */
    ghIssues: (repo, limit = 20) => {
      const q = new URLSearchParams({ repo: String(repo || '') });
      q.set('limit', String(Number(limit) || 20));
      return request('v1/gh/issues?' + q.toString());
    },
    ghIssue: (repo, number) =>
      request('v1/gh/issues/' + enc(String(number == null ? '' : number)) + '?repo=' + enc(String(repo || ''))),
    ghIssueComment: (repo, number, body, subject) =>
      request('v1/gh/issues/' + enc(String(number == null ? '' : number)) + '/comments',
        { method: 'POST', body: { repo: String(repo || ''), body: String(body || ''), ...(subject ? { subject } : {}) } }),
    designDraft: (repo, path) => request('v1/design-docs/draft/' + enc(repo) + '/' + enc(path)),
    designDocPDF: (repo, path, sha, signal) => request('v1/design-docs/' + enc(repo) + '/' + enc(path) +
      '?format=pdf&sha=' + enc(sha || ''), { pdf: true, signal, timeout: 50000 }),
    designDocs: () => request('v1/design-docs'),
    designDoc: (repo, path, signal) => request('v1/design-docs/' + enc(repo) + '/' + enc(path), { signal }),
    /* 设计文档生命周期（停用/恢复/物理删除）：baseSha=打开时读到的 HEAD sha（乐观锁）。
     * 删除须二次确认后才带 confirm=true——未确认服务端回 409 needsConfirm，零副作用。 */
    designDocLifecycle: (action, repo, path, body, signal) => request('v1/design-docs/lifecycle',
      { method: 'POST', body: { ...body, action, repo, path }, signal }),
    designDocDelete: (repo, path, body, signal) => request('v1/design-docs/' + enc(repo) + '/' + enc(path) + '?confirm=true',
      { method: 'DELETE', body, signal }),
    /* scheme 设计分面（issue #277——覆盖盘点缺哪补哪 + 单 kind 设计态/运行时态分面）。 */
    schemeDesignFacets: () => request('v1/scheme/design-facets'),
    schemeDesignFacet: (kind, name, scope) => {
      const query = new URLSearchParams();
      if (name) query.set('name', name);
      if (scope) query.set('scope', scope);
      return request('v1/scheme/design-facets/' + enc(String(kind || '')) + (query.size ? '?' + query : ''));
    },
    /* V-16/V-17/V-18/V-21（2026-11-26 概念可见性批）：上下文索引 / 逐次正文史 / 历史快照 / 送达投影 / 代码审核只读面 */
    contextIndex: () => request('v1/context/index'),
    /* 上下文检索面（按 q 找相关文档块，score/why 由服务端给出——设计文档修改页右栏「相关性」）。 */
    contextFind: (q, limit = 6, filters = {}, signal) => {
      const params = new URLSearchParams({ q: String(q || ''), k: String(Number(limit || 6)) });
      for (const [key, value] of Object.entries(filters)) if (value) params.set(key, value);
      return request('v1/context/find?' + params, { signal });
    },
    docHistory: (kind, scope, name) =>
      request('v1/doc-history/' + enc(kind) + '/' + enc(name) + '?scope=' + enc(scope || 'global')),
    applyHistory: (kind, scope, name) =>
      request('v1/history/' + enc(kind) + '/' + enc(name) + '?scope=' + enc(scope || 'global') + '&limit=100'),
    revContent: (kind, scope, name, rv) =>
      request('v1/rev-content/' + enc(kind) + '/' + enc(name) + '?scope=' + enc(scope || 'global') + '&rv=' + enc(String(rv))),
    deliveries: () => request('v1/notifications/deliveries'),
    codeAuditFindings: () => request('v1/code-audit/findings'),
    /* #202 devops usage plugin（status=声明准入+开关；session=单会话 usage；toggle=开关镜像）。
     * #214：summary=session-stats/v1 窗口汇总（session-summary 只读 op）。
     * 关态由后端闸保证零 magpie 出网；前端仅开启时调用 usageSession/usageSummary。 */
    usageStatus: () => request('v1/usage/status'),
    usageSession: (ref) => request('v1/usage/session?ref=' + encodeURIComponent(String(ref == null ? '' : ref))),
    usageSummary: (window, scope) => request('v1/usage/summary?window=' + encodeURIComponent(String(window || '24h')) +
      (scope ? '&scope=' + encodeURIComponent(String(scope)) : '')),
    usageToggle: (enabled) => request('v1/usage/toggle', { method: 'POST', body: { enabled: enabled === true } }),
    /* #255 llm-metric-system / magpie-metric-system-instance（声明读面 + magpie 指标/健康/安装）。
     * install 写面由 ConnectorOps config.writeEnabled 控制：关闭=403（页面显示形态，不静默降级）。 */
    metricSystem: () => request('v1/metric-system'),
    magpieMetric: (window, groupBy) => request('v1/connectops/magpie/metric-query?window=' +
      encodeURIComponent(String(window || '1h')) + '&groupBy=' + encodeURIComponent(String(groupBy || 'model'))),
    magpieHealth: () => request('v1/connectops/magpie/health'),
    // #354 per-workflow workflow metric 聚合（四族起步 + 日曲线）
    workflowMetrics: (wf, from, to) => {
      const q = new URLSearchParams();
      if (wf) q.set('wf', String(wf));
      if (from) q.set('from', String(from));
      if (to) q.set('to', String(to));
      const qs = q.toString();
      return request('v1/metrics/workflows' + (qs ? '?' + qs : ''));
    },
    magpieInstall: (params) => request('v1/connectops/magpie/install', { method: 'POST', body: { ...(params || {}) } }),
    /* #261 global Skill 面：清单/单条/自然语言草稿/落盘/启停/dry-run。
     * 写面与 apply 同门（后端 --allow-apply + global/write 权限）；dry-run 只读不执行。 */
    skills: () => request('v1/skills'),
    /* Provider 面（provider.md 规则 8）：某 Provider 沉淀的技能缓存清单（含失效条目）。 */
    skillsOf: (provider) => request('v1/skills?provider=' + enc(String(provider == null ? '' : provider))),
    skill: (name) => request('v1/skills/' + enc(String(name == null ? '' : name))),
    skillDraft: (payload) => request('v1/skills/draft', { method: 'POST', body: { ...(payload || {}) } }),
    saveSkill: (payload) => request('v1/skills', { method: 'POST', body: { ...(payload || {}) } }),
    toggleSkill: (name, enabled) => request('v1/skills/' + enc(String(name == null ? '' : name)) + '/toggle',
      { method: 'POST', body: { enabled: enabled === true } }),
    dryRunSkill: (name) => request('v1/skills/' + enc(String(name == null ? '' : name)) + '/dry-run',
      { method: 'POST', body: {} }),
    /* ---------- 写通路（唯一入口——客户端零旁路） ---------- */
    apply: (payload) => request(P.apply, { method: 'POST', body: payload }),
    saveDraft: (payload) => request(P.drafts, { method: 'POST', body: payload }),
    /* 同 anchor 批量作废（req-proposal-discuss-and-reapply）：keep 保留，其余同源未终态稿
     * 标 supersededBy（物理保留可审计）；旧后端缺席=调用方回退自动互斥/直写。 */
    supersedeDrafts: (payload) => request(P.drafts + '/supersede', { method: 'POST', body: payload }),
    /* 事件注入通路（§19 R3——人工批闸/点火/取消族；部署=宿主路由 /core-console/event-publish
     * （绝对词位——经 plugin 注入主体，source=human 服务端强制）。 */
    /* 事件注入通路（§19 R3——人工批闸/点火/取消族）。#351 修复：直连同源部署先打
     * POST v1/events（主体随请求体声明，source 恒服务端判定=human）；仅插件代理部署
     * （代理只放 GET / 写面走宿主注入）才回退宿主路由 /core-console/event-pub。
     * 此前恒打 /core-console/event-pub——独立 apiserver 部署无此路由（404），welcome/
     * approvals/run 详情的全部批闸动作（ApprovalGranted/Rejected）从未到达引擎，
     * run 挂到审批超时被收割整链白跑（run 29100/29128-29131 实证）。 */
    eventPub: async (payload) => {
      const direct = await request('v1/events', { method: 'POST', body: { ...payload, subject: consoleSubjectOf() } });
      if (direct && (direct.status === 404 || direct.status === 405)) {
        return request('/core-console/event-pub', { method: 'POST', body: payload });
      }
      return direct;
    },
  };
}
