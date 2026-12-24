/* router.js —— hash 路由（#/seg/seg）。纯解析/匹配函数与 DOM 装配分离——前者机械直测。
 * 路径段整段单次编码（%2F 形——task id / designdoc path 同形态）：先按 '/' 切段再逐段解码。
 * 形态兼容旧 console 全量路由：#/welcome #/obj(/:kind(/:scope/:name)) #/events #/event/:id
 * #/tasks #/task/:id #/report #/doc/:name #/doc/:kind/:scope/:name #/chat/:agent #/session/:id
 * #/headless/:sid（#51 run→session 下钻执行会话）
 * #/approvals #/inbox #/proposals #/workflows #/wf/:name(/r/:n) #/tree #/docs
 * #/approval/:id（#160 待批项整页详情——深链可复制）
 * #/designdoc(/:repo/:path) #/connectors #/s/:name。
 * #74（2026-11-29）：#/objlist 对象清单一等路由（与 #/obj 同族）——在 resolve 阶段
 * 把 objlist 别名映射到已注册的 obj 屏 handler（main.js 零改动），route 名保留 objlist，
 * 由 objects.js 据此分派「清单屏」；#/obj/:kind/:scope/:name 仍是单对象编辑，旧链接照常可用。
 * #22（2026-11-28 R-UX-3 同族）：需参数裸路径（#/task #/doc #/wf…）兜底=「缺参数+可点出口」，
 * 不再把 :agent 这类工程参数拼写甩给人。 */

import { esc } from './format.js';
import { routeCandidatesOf } from './trace.js';

/* 需参数裸路径的人话出口（键=裸路径首段；只在「已注册模式的前缀命中」时启用——
 * 不给未注册路由编造出口）。#/chat 的常规落点是显式 chat 路由（#207 起=会话 list 全屏页），
 * 此处保留同形态出口供「只注册 chat/:agent」的嵌入宿主/兜底路径使用。 */
const PARAM_EXITS = {
  chat: { go: 'chat', label: '进入会话' },
  session: { go: 'chat', label: '回会话' },
  headless: { go: 'workflows', label: '回流程运行' },
  task: { go: 'tasks', label: '回任务中心' },
  event: { go: 'events', label: '回事件管控' },
  doc: { go: 'obj', label: '回对象工作台' },
  wf: { go: 'workflows', label: '回流程运行' },
  prop: { go: 'proposals', label: '回提案' },
  approval: { go: 'approvals', label: '回人机协同' },
  s: { go: 'home', label: '回首页' },
  service: { go: 'home', label: '回对话' },
};

/* 未知路径候选的可读落点名（#120：拼错路径给「你是不是想找」而不是死胡同）。 */
const ROUTE_LABELS = {
  home: 'Welcome', welcome: 'Welcome', overview: 'Welcome', events: '事件管控', tasks: '任务中心', approvals: '人机协同', metrics: '指标',
  approval: '审批详情',
  proposals: '提案', workflows: '流程运行', docs: '文档与资产', tags: '标签', audit: '审计报告',
  connectors: '连接层', tree: '对象树', concepts: '系统管理', deploy: '部署状态',
  /* #466：alias 形态（canonical 落点人话名——建议项与路由表同源） */
  'dev-home': 'dev 工作台', 'deploy-view': '部署视图',
};

/** 解析 hash → 已解码段数组（空 hash=[]；查询串剥除；非法编码段原样保留不抛）。
 * #120：#!/ 与 #! 是裸 hashbang（无路径）——按空 hash 处理，交默认路由兜底。 */
export function parseHash(hash) {
  let h = String(hash || '').replace(/^#!?\/?/, '');
  h = h.split('?')[0];
  if (h === '') return [];
  return h.split('/').map((s) => {
    try { return decodeURIComponent(s); } catch { return s; }
  });
}

/** 模式匹配：':x'=参数段；字面段须全等。匹配失败=null；成功=params 对象。 */
export function matchSegs(pattern, segs) {
  const ps = String(pattern).split('/');
  if (ps.length !== segs.length) return null;
  const params = {};
  for (let i = 0; i < ps.length; i++) {
    const p = ps[i];
    const s = segs[i];
    if (p.charAt(0) === ':') params[p.slice(1)] = s;
    else if (p !== s) return null;
  }
  return params;
}

/** 路由器工厂（createRouter 不触 DOM——只有 mount/render 访问 location）。 */
export function createRouter(opts = {}) {
  const routes = [];
  let viewEl = null;
  let current = { route: '', pattern: '', segs: [], params: {} };
  let renderedHash;
  let routeLifetime;
  const listScroll = new Map();

  function rememberListScroll(hash) {
    const path = parseHash(hash);
    if (!['proposals', 'tasks', 'docs', 'designdoc', 'obj', 'objlist', 'chatlist'].includes(path[0]) ||
        path.length > (['obj', 'objlist', 'chatlist'].includes(path[0]) ? 2 : 1)) return;
    if (listScroll.size >= 64) listScroll.delete(listScroll.keys().next().value);
    listScroll.set(hash, viewEl.scrollTop || 0);
  }

  function restoreListScroll(sought, signal) {
    if (!sought || typeof MutationObserver === 'undefined') return;
    let timer;
    const finish = () => {
      observer.disconnect();
      clearTimeout(timer);
      signal.removeEventListener('abort', finish);
    };
    const restore = () => {
      if (viewEl.scrollHeight - viewEl.clientHeight < sought) return;
      finish();
      viewEl.scrollTop = sought;
    };
    const observer = new MutationObserver(restore);
    observer.observe(viewEl, { childList: true, subtree: true });
    signal.addEventListener('abort', finish, { once: true });
    timer = setTimeout(finish, 8000);
    restore();
  }

  function resolve(segs) {
    for (const r of routes) {
      const params = matchSegs(r.pattern, segs);
      if (params) return { r, params };
    }
    /* #74 对象清单一等路由：objlist 是 obj 屏的同族别名——未显式注册 objlist 时，
     * 把首段换成 obj 再匹配既有 obj 屏 handler，命中后带 alias 标记，render 保留
     * route='objlist' 供 objects.js 分派清单屏。旧 #/obj 链接与全部参数形式原样工作。 */
    if (segs && segs[0] === 'objlist') {
      const aliased = ['obj'].concat(segs.slice(1));
      for (const r of routes) {
        const params = matchSegs(r.pattern, aliased);
        if (params) return { r, params, alias: true };
      }
    }
    return null;
  }

  /** 裸路径「缺参数」诊断：segs 是某已注册模式的前缀且下一段为 :param → 报缺失参数名；
   * 完全不相干的形态仍走未知路径。 */
  function missingParamOf(segs) {
    for (const r of routes) {
      const ps = r.pattern.split('/');
      if (ps.length <= segs.length) continue;
      let prefix = true;
      for (let i = 0; i < segs.length; i++) {
        if (ps[i].charAt(0) === ':' || ps[i] !== segs[i]) { prefix = false; break; }
      }
      if (prefix && ps[segs.length].charAt(0) === ':') {
        return ps.slice(segs.length).filter((p) => p.charAt(0) === ':').map((p) => p.slice(1));
      }
    }
    return null;
  }

  function notFoundHtml(segs, missing) {
    const exit = missing && PARAM_EXITS[segs[0]];
    const act = (exit
      ? '<button class="btn btn-primary" data-go="' + esc(exit.go) + '">' + esc(exit.label) + '</button> '
      : '') + '<button class="btn' + (exit ? ' btn-secondary' : ' btn-primary') + '" data-go="home">回首页</button>';
    /* #120：未知路径给相似候选出口（按路径相似度排，先看候选再回首页）。 */
    const cands = missing ? [] : routeCandidatesOf(segs, routes.map((r) => r.pattern), PARAM_EXITS, ROUTE_LABELS);
    const candHtml = cands.length
      ? '<div class="small faint mt-25" >你是不是想找：</div><div class="e-act">' +
        cands.map((c) => '<button class="btn btn-secondary sm" data-go="' + esc(c.go) + '">' + esc(c.label) + '</button>').join(' ') +
        '</div>'
      : '';
    if (missing) {
      return '<div class="view-inner">' +
        '<div class="empty"><div class="e-title">缺参数：' + missing.map((p) => '<code>' + esc(p) + '</code>').join('、') + '</div>' +
        '<div class="small faint">这个地址少了参数——不用手拼，点下面入口进。</div>' +
        '<div class="e-act">' + act + '</div></div></div>';
    }
    return '<div class="view-inner">' +
      '<div class="empty"><div class="e-title">未知路径（' + esc(segs.join('/')) + '）</div>' +
      '<div class="small faint">可在左侧导航找到对应页面——或从首页对话进入。</div>' +
      '<div class="e-act">' + act + '</div>' + candHtml + '</div></div>';
  }

  const api = {
    /** 注册屏（pattern 如 'wf/:name/r/:n'；fn(viewEl, params, ctx)）。 */
    route(pattern, fn) { routes.push({ pattern: String(pattern), fn }); return api; },
    resolve,
    get current() { return current; },
    /** 导航（location.hash 变化触发 render；同址=强制重渲染）。 */
    go(path) {
      if (typeof location === 'undefined') return;
      const h = '#/' + String(path || '').replace(/^\/+/, '');
      if (location.hash === h) api.render();
      else location.hash = h;
    },
    /** 装配：挂容器 + 监听 hashchange + 首渲染。 */
    mount(el) {
      viewEl = el;
      if (typeof window !== 'undefined') {
        window.addEventListener('hashchange', () => api.render());
      }
      api.render();
      return api;
    },
    /** 解析当前 hash → 匹配屏执行。 */
    render() {
      if (!viewEl || typeof location === 'undefined') return null;
      const hash = location.hash;
      const moved = renderedHash !== hash;
      if (moved) {
        if (renderedHash !== undefined) rememberListScroll(renderedHash);
        routeLifetime?.abort();
        routeLifetime = new AbortController();
        renderedHash = hash;
        viewEl.onclick = null;
        viewEl.oninput = null;
        viewEl.scrollTop = 0;
      }
      const signal = routeLifetime.signal;
      const segs = parseHash(hash);
      if (!segs.length) segs.push(opts.defaultRoute || 'home');
      const hit = resolve(segs);
      if (!hit) {
        current = { route: '404', pattern: '', segs, params: {}, signal };
        viewEl.innerHTML = notFoundHtml(segs, missingParamOf(segs));
        return null;
      }
      /* #74：别名命中（objlist）保留清单 route 名——objects.js 据此分派清单屏；
       * 显式注册的 objlist 路由按 pattern 首段自然得 objlist，两条路同归。 */
      current = { route: hit.alias ? 'objlist' : hit.r.pattern.split('/')[0],
        pattern: hit.alias ? 'objlist' : hit.r.pattern, segs, params: hit.params, signal };
      hit.r.fn(viewEl, hit.params);
      if (moved) restoreListScroll(listScroll.get(hash), signal);
      return hit.r;
    },
  };
  return api;
}
