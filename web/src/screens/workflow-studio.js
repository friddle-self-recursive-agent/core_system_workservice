/* 工作流配置表单与 Provider 抽屉。节点编辑按 Scheme 中的 unit 选择组件。 */
import yaml from 'js-yaml';
import { editWorkflowNode, nodeUnitOptions } from './workflow-node-editor.js';
import { esc } from '../core/format.js';
import { chip, chipGo, docRoute } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { defaultLoopSpec, buildWorkflowYaml, wfGraphHtml, bindWfGraphHover, UNIT_CHIP } from './workflow-spec.js';
import { MIHOMO_PROXY, DEFAULT_NO_PROXY, listOf, providerKindOf, networkFieldsOf, networkProviderYaml } from './network-config.js';
/** 设计表行渲染（模块级——studio 首渲染与弹窗保存后重渲染同源）。 */
const phaseName = n => typeof n === 'string' ? n : n?.name;
function nodeRowHtml(n, i, defProvider) {
  if (typeof n === 'string') {
    return `<tr class="clickable" data-node-edit="${esc(n)}"><td class="mono small">${i + 1}. ${esc(n)}</td>` +
      `<td>${chip(n, 'acc')}</td><td colspan="5">${esc(tr('仅声明相位'))}</td></tr>`;
  }
  return `<tr class="clickable" data-node-edit="${esc(n.name || '')}"  title="${esc(tr('点击编辑节点细节配置'))}">` +
    `<td class="mono small">${i + 1}. ${esc(n.name || '')}</td>` +
    `<td>${chip(n.phase || '—', 'acc')}</td>` +
    `<td><b>${esc(n.title || '')}</b></td>` +
    `<td class="mono small">${chip(n.unit === 'gate' ? tr('控制节点') : (n.unit || 'connectops'), UNIT_CHIP[n.unit] || 'mute')}</td>` +
    `<td class="mono small">${n.connector ? `<span class="lk" data-open-conn="${esc(n.connector)}">${esc(n.connector)}</span>` : '—'}${n.op ? ` · ${esc(n.op)}` : ''}</td>` +
    `<td><span class="chip acc tiny click" data-open-provider="${esc(n.provider || defProvider)}" title="${esc(tr('点击配置 OpenAIProvider 账号/baseUrl/模型映射'))}">Provider: ${esc(n.provider || defProvider)}</span> ` +
    `${chip('tier:' + (n.modelTier || 'standard'), n.modelTier === 'high' ? 'warn' : 'mute')}</td>` +
    `<td class="small mono">${Array.isArray(n.refRules) && n.refRules.length ? esc(n.refRules.join(', ')) : '—'}${Array.isArray(n.refTags) && n.refTags.length ? ' <span class="faint">tag:</span>' + esc(n.refTags.join(',')) : ''}</td>` +
    `</tr>`;
}

/** 四大设计表 + 以人为本可视化配置工作台 HTML */
export function workflowStudioHtml(wf, usedName) {
  const cfg = defaultLoopSpec(usedName, wf && wf.spec);
  const scope = (wf && wf.primaryScope) || 'global';
  const yamlText = (wf && wf.rawYaml) ? String(wf.rawYaml) : buildWorkflowYaml(cfg, scope);

  const condRowsHtml = (cfg.conditions || []).map((c, idx) =>
    `<div class="mini-row d-flex gap-2 align-items-center flex-wrap" data-wf-cond-row="${idx}">` +
      `<input type="checkbox" data-cond-req="${idx}" ${c.required !== false ? 'checked' : ''} title="必过硬门" />` +
      `<select class="inp w-110" data-cond-kind="${idx}">` +
        ['code', 'test', 'agent', 'probe', 'custom'].map((k) => `<option value="${k}" ${c.kind === k ? 'selected' : ''}>${k}</option>`).join('') +
      `</select>` +
      `<input class="inp kit-flex-2 mw-200" data-cond-title="${idx}" value="${esc(c.title || '')}" placeholder="验收条件描述"  />` +
      `<input class="inp mono kit-flex-1 mw-160" data-cond-cmd="${idx}" value="${esc(c.command || '')}" placeholder="执行命令或 ConnectorOps/op"  />` +
      `<button type="button" class="btn tiny mute" data-cond-del="${idx}">删除</button>` +
    `</div>`
  ).join('');

  const postActRowsHtml = (cfg.postActions || []).map((a, idx) =>
    `<div class="mini-row d-flex gap-2 align-items-center flex-wrap" data-wf-act-row="${idx}">` +
      `<input type="checkbox" data-act-en="${idx}" ${a.enabled !== false ? 'checked' : ''} title="启用此收尾动作" />` +
      `<select class="inp w-140" data-act-kind="${idx}">` +
        ['doc-lifecycle', 'status-writeback', 'notify', 'custom'].map((k) => `<option value="${k}" ${a.kind === k ? 'selected' : ''}>${k}</option>`).join('') +
      `</select>` +
      `<select class="inp w-170" data-act-policy="${idx}">` +
        `<option value="invalidate" ${(a.action || cfg.bugDocPolicy) === 'invalidate' ? 'selected' : ''}>标记失效 (invalidate)</option>` +
        `<option value="delete" ${(a.action || cfg.bugDocPolicy) === 'delete' ? 'selected' : ''}>删除文档 (delete)</option>` +
        `<option value="keep" ${(a.action || cfg.bugDocPolicy) === 'keep' ? 'selected' : ''}>保留不删除 (keep)</option>` +
      `</select>` +
      `<input class="inp kit-flex-2 mw-220" data-act-title="${idx}" value="${esc(a.title || '')}" placeholder="收尾动作说明"  />` +
      `<button type="button" class="btn tiny mute" data-act-del="${idx}">删除动作</button>` +
    `</div>`
  ).join('');

  const designNodesHtml = (cfg.phases || []).map((n, i) => nodeRowHtml(n, i, cfg.provider)).join('');

  return `
  <div data-wf-studio>
  <h2 class="sec-title">${esc(tr('流程设计：每一步做什么、怎么流转'))}</h2>
  <div class="card">
    <div class="card-h">
      <span class="h-title">${esc(tr(String((cfg.phases || []).length) + ' 节点流程链（多起点 / 条件分叉——分支由判断结果决定；点击节点或列表行可编辑）'))}</span>
      <button type="button" class="btn tiny acc" data-open-provider="${esc(cfg.provider)}">${esc(tr('配置默认 OpenAIProvider (' + cfg.provider + ')'))}</button>
    </div>
    <div class="card-b ovx-auto">
      <div class="wf-graph-scroll" data-node-graph>${wfGraphHtml(cfg.phases, cfg.transitions)}</div>
    </div>
  </div>

  <div class="card mt-3">
    <div class="card-h">
      <span class="h-title">${esc(tr(String((cfg.phases || []).length) + ' 节点主干设计表（点击任意行编辑节点细节配置）'))}</span>
      <div class="d-flex gap-2 align-items-center">
        <button type="button" class="btn tiny acc" data-node-add>${esc(tr('+ 添加节点'))}</button>
        <button type="button" class="btn tiny acc" data-open-provider="${esc(cfg.provider)}">${esc(tr('配置默认 OpenAIProvider (' + cfg.provider + ')'))}</button>
      </div>
    </div>
    <div class="card-b ovx-auto">
      <div class="small faint mb-2">
      </div>
      <table class="tbl">
        <thead><tr><th>节点</th><th>相位</th><th>职责说明</th><th>执行单元</th><th>ConnectorOps / 算子</th><th>OpenAIProvider / 模型分级</th><th>ref 规则 / ref tag</th></tr></thead>
        <tbody data-node-tbody>${designNodesHtml}</tbody>
      </table>
    </div>
  </div>

  <div data-node-editor></div>
  <div data-provider-drawer></div>

  <h2 class="sec-title">${esc(tr('可视化配置：改完保存即生效'))}</h2>
  <div class="card">
    <div class="card-h">
      <span class="h-title">${esc(usedName)} · ${esc(tr('全节点参数、自动审批、验收条件与临时 BugDoc 收尾策略配置'))}</span>
      <div>
        ${cfg.undeletable ? chip(tr('内置保护：不可删除'), 'warn') : ''}
        ${cfg.immutableNodes ? chip(tr('主干节点拓扑锁定（参数可配）'), 'acc') : chip(tr('节点可加删（draft→apply）'), 'ok')}
      </div>
    </div>
    <div class="card-b">
      <div  class="kx-display-grid kx-grid-template-columns-repeat-auto-fit-minmax-280px-1fr kx-gap-12px kx-margin-bottom-14px">
        <div class="card m-0"><div class="card-h"><span class="h-title">${esc(tr('A. 总控开关与全局规则引用'))}</span></div><div class="card-b">
          <div class="mt-2">
            <label class="d-flex align-items-center gap-2 clickable">
              <input type="checkbox" data-cfg="enabled" ${cfg.enabled ? 'checked' : ''} />
              <span><b>${esc(tr('启用此工作流 (spec.enabled)'))}</b> ${esc(tr('（出厂默认不启动；core-system 自我迭代显式开启）'))}</span>
            </label>
          </div>
          <div class="mt-2">
            <div class="small faint">${esc(tr('涉及服务 (services.involved)'))}</div>
            <input class="inp w-100" data-cfg="servicesInvolved" value="${esc(cfg.servicesInvolved)}"  />
          </div>
          <div class="mt-2">
            <div class="small faint">${esc(tr('Session/Agent 默认引用全局规则 (globalRuleRefs)'))}</div>
            <input class="inp mono w-100" data-cfg="globalRuleRefs" value="${esc(cfg.globalRuleRefs)}"  />
            <label class="small faint">${esc(tr('导入规则与记忆 (imports)'))}
            <input class="inp mono w-100" data-cfg="imports" value="${esc(cfg.imports || '')}" placeholder="MemoryScheme/global/default"  /></label>
          </div>
        </div></div>

        <div class="card m-0"><div class="card-h"><span class="h-title">${esc(tr('B. 节点 1（监听日志与 Event 过滤 + ConnectorOps 收集）'))}</span></div><div class="card-b">
          <div class="kit-grid-2col-110 mt-2">
            <div>
              <div class="small faint">${esc(tr('监听事件类型'))}</div>
              <input class="inp mono w-100" data-cfg="logEvents" value="${esc(cfg.logEvents)}"  />
            </div>
            <div>
              <div class="small faint">${esc(tr('最低日志级别'))}</div>
              <select class="inp w-100" data-cfg="logMinLevel">
                ${['debug', 'info', 'warn', 'error', 'fatal'].map((l) => `<option value="${l}" ${cfg.logMinLevel === l ? 'selected' : ''}>${l}</option>`).join('')}
              </select>
            </div>
          </div>
          <div  class="kx-margin-top-6px kx-display-grid kx-grid-template-columns-1fr-1fr kx-gap-6px">
            <div>
              <div class="small faint">${esc(tr('过滤 Service'))}</div>
              <input class="inp mono w-100" data-cfg="logServices" value="${esc(cfg.logServices)}"  />
            </div>
            <div>
              <div class="small faint">${esc(tr('日志关键词/正则过滤'))}</div>
              <input class="inp mono w-100" data-cfg="logKeyword" value="${esc(cfg.logKeyword)}"  />
            </div>
          </div>
          <div  class="kx-margin-top-6px kx-display-grid kx-grid-template-columns-1fr-110px-auto kx-gap-6px kx-align-items-end">
            <div>
              <div class="small faint">${esc(tr('日志收集 ConnectorOps'))}</div>
              <input class="inp mono w-100" data-cfg="collectorConnector" value="${esc(cfg.collectorConnector)}"  />
            </div>
            <div>
              <div class="small faint">${esc(tr('收集算子 op'))}</div>
              <input class="inp mono w-100" data-cfg="collectorOp" value="${esc(cfg.collectorOp)}"  />
            </div>
            <button type="button" class="btn tiny acc" data-develop-collector title="当日志收集 ConnectorOps 缺失或为骨架时，直接拉出代码开发任务并打开编辑">${esc(tr('拉出代码开发/编辑'))}</button>
          </div>
          <div  class="kx-margin-top-6px kx-display-grid kx-grid-template-columns-auto-100px-1fr kx-gap-6px kx-align-items-center">
            <label><input type="checkbox" data-cfg="timerEnabled" ${cfg.timerEnabled ? 'checked' : ''} /> ${esc(tr('定时触发'))}</label>
            <input class="inp mono" data-cfg="timerInterval" value="${esc(cfg.timerInterval)}" placeholder="30m" />
            <input class="inp mono" data-cfg="timerCron" value="${esc(cfg.timerCron)}" placeholder="*/30 * * * *" />
          </div>
        </div></div>

        <div class="card m-0"><div class="card-h"><span class="h-title">${esc(tr('C. 节点 3（审批 / 自动判断审批）& 节点 4（Doc Apply 第二入口）'))}</span></div><div class="card-b">
          <div class="kit-grid-2col-110 mt-2">
            <div>
              <div class="small faint">${esc(tr('节点 3 审批模式 (approval.mode)'))}</div>
              <select class="inp w-100" data-cfg="approvalMode">
                <option value="agent" ${cfg.approvalMode === 'agent' ? 'selected' : ''}>agent（Agent 按规则自动判断审批）</option>
                <option value="auto" ${cfg.approvalMode === 'auto' ? 'selected' : ''}>auto（全自动放行不挂起）</option>
                <option value="human" ${cfg.approvalMode === 'human' ? 'selected' : ''}>human（人工审批挂起）</option>
              </select>
            </div>
            <div>
              <div class="small faint">${esc(tr('自动放行最高风险'))}</div>
              <select class="inp w-100" data-cfg="approvalMaxRisk">
                ${['low', 'medium', 'high'].map((r) => `<option value="${r}" ${cfg.approvalMaxRisk === r ? 'selected' : ''}>${r}</option>`).join('')}
              </select>
            </div>
          </div>
          <div class="mt-15">
            <div class="small faint">${esc(tr('Agent 自动审批判断准则 (autoCriteria)'))}</div>
            <input class="inp w-100" data-cfg="approvalCriteria" value="${esc(cfg.approvalCriteria)}"  />
          </div>
          <p class="small faint">系统变动由 SystemChannel 生成计划，获批后按阶段执行。</p>
        </div></div>

        <div class="card m-0"><div class="card-h"><span class="h-title">${esc(tr('D. 节点 5 & 7（developer-system / deploy-system 逐层绑定）'))}</span></div><div class="card-b">
          <div class="kit-grid-2col-130 mt-2">
            <div>
              <div class="small faint">${esc(tr('研发系统 (developer-system)'))}</div>
              <input class="inp mono w-100" data-cfg="devService" value="${esc(cfg.devService)}"  />
            </div>
            <div>
              <div class="small faint">${esc(tr('来源策略 (逐层询问)'))}</div>
              <select class="inp w-100" data-cfg="devResolution">
                <option value="default" ${cfg.devResolution === 'default' ? 'selected' : ''}>default (默认开源习惯)</option>
                <option value="install" ${cfg.devResolution === 'install' ? 'selected' : ''}>install (模板安装)</option>
                <option value="import" ${cfg.devResolution === 'import' ? 'selected' : ''}>import (导入已有系统)</option>
              </select>
            </div>
          </div>
          <div  class="kx-margin-top-6px kx-display-grid kx-grid-template-columns-1fr-1fr-80px kx-gap-6px">
            <input class="inp mono" data-cfg="devBranchPrefix" value="${esc(cfg.devBranchPrefix)}" placeholder="分支前缀 agent/" title="开源习惯：分支前缀" />
            <input class="inp mono" data-cfg="devWorktreeDir" value="${esc(cfg.devWorktreeDir)}" placeholder="worktrees/" title="开源习惯：worktree 目录" />
            <input class="inp mono" data-cfg="devMaxLines" value="${esc(String(cfg.devMaxLines))}" placeholder="800" title="单文件行数上限" />
          </div>
          <div class="kit-grid-2col-130 mt-2">
            <div>
              <div class="small faint">${esc(tr('发布系统 (deploy-system)'))}</div>
              <input class="inp mono w-100" data-cfg="deployService" value="${esc(cfg.deployService)}"  />
            </div>
            <div>
              <div class="small faint">${esc(tr('来源策略 (逐层询问)'))}</div>
              <select class="inp w-100" data-cfg="deployResolution">
                <option value="default" ${cfg.deployResolution === 'default' ? 'selected' : ''}>default (默认宿主发布)</option>
                <option value="install" ${cfg.deployResolution === 'install' ? 'selected' : ''}>install (模板安装)</option>
                <option value="import" ${cfg.deployResolution === 'import' ? 'selected' : ''}>import (导入外部发布)</option>
              </select>
            </div>
          </div>
        </div></div>
      </div>

      <div class="card mb-3"><div class="card-h"><span class="h-title">${esc(tr('E. 节点 6（验收 Verify 配置 —— 怎么验收、验收条件可自由添加/删除）'))}</span></div><div class="card-b">
        <div class="d-flex justify-content-between align-items-center flex-wrap gap-2 mb-2">
          <div class="d-flex gap-2 align-items-center">
            <select class="inp" data-cfg="verifyMode">
              <option value="both" ${cfg.verifyMode === 'both' ? 'selected' : ''}>both（代码审核 + Agent 验收）</option>
              <option value="code" ${cfg.verifyMode === 'code' ? 'selected' : ''}>code（仅代码规则审核）</option>
              <option value="agent" ${cfg.verifyMode === 'agent' ? 'selected' : ''}>agent（仅 Agent 探针验收）</option>
              <option value="human" ${cfg.verifyMode === 'human' ? 'selected' : ''}>human（人工确认验收）</option>
            </select>
            <select class="inp" data-cfg="verifyOnFail">
              <option value="retry-develop" ${cfg.verifyOnFail === 'retry-develop' ? 'selected' : ''}>未通过：打回 developer-system 重修</option>
              <option value="block" ${cfg.verifyOnFail === 'block' ? 'selected' : ''}>未通过：阻断并上报</option>
              <option value="ask" ${cfg.verifyOnFail === 'ask' ? 'selected' : ''}>未通过：转人工裁决</option>
            </select>
            <button type="button" class="btn tiny acc" data-cond-add>${esc(tr('+ 添加验收条件'))}</button>
          </div>
        </div>
        <div data-wf-cond-list>${condRowsHtml}</div>
      </div></div>

      <div class="card mb-3"><div class="card-h"><span class="h-title">${esc(tr('F. 节点 8（总结归档 Reporting 通用解释器收尾动作 —— 临时 BugDoc 默认可标记失效/删除/选择不删除，动作项可自由增删）'))}</span></div><div class="card-b">
        <div class="d-flex justify-content-between align-items-center flex-wrap gap-2 mb-2">
          <div class="d-flex gap-2 align-items-center">
            <span class="small faint">${esc(tr('临时 BugDoc 默认策略：'))}</span>
            <select class="inp" data-cfg="bugDocPolicy">
              <option value="invalidate" ${cfg.bugDocPolicy === 'invalidate' ? 'selected' : ''}>标记失效归档 (invalidate)</option>
              <option value="delete" ${cfg.bugDocPolicy === 'delete' ? 'selected' : ''}>删除临时 BugDoc (delete)</option>
              <option value="keep" ${cfg.bugDocPolicy === 'keep' ? 'selected' : ''}>保留不删除 (keep)</option>
            </select>
            <label class="d-flex align-items-center gap-1"><input type="checkbox" data-cfg="statusWriteback" ${cfg.statusWriteback ? 'checked' : ''} /> ${esc(tr('回写 InSync'))}</label>
            <button type="button" class="btn tiny acc" data-act-add>${esc(tr('+ 添加收尾动作'))}</button>
          </div>
        </div>
        <div data-wf-act-list>${postActRowsHtml}</div>
      </div></div>

      <details class="ex-block" open>
        <summary class="ex-sum"><span class="ex-chev">▶</span><b>${esc(tr('Workflow 完整 YAML 声明（解释器权威源，表单联动实时生成，也可直接编辑 YAML）'))}</b></summary>
        <div class="ex-body">
          <textarea class="inp mono kx-width-100 kx-font-size-12px kx-line-height-1-45" data-wf-yaml rows="18">${esc(yamlText)}</textarea>
        </div>
      </details>

      <div class="mt-3 d-flex gap-3 align-items-center flex-wrap">
        <button type="button" class="btn btn-primary" data-wf-save>${esc(tr('保存并 Apply 工作流配置'))}</button>
        <button type="button" class="btn mute" data-wf-sync-yaml>${esc(tr('从上方表单重新生成 YAML'))}</button>
        <span class="small faint" data-wf-save-msg></span>
      </div>
    </div>
  </div></div>`;
}

/** 绑定可视化配置工作台交互（增删验收条件、增删收尾动作、拉出 ConnectorOps 开发任务、打开 OpenAIProvider 配置、Apply 保存） */
export function bindWorkflowStudio(el, ctx, wf, usedName, onSaved, declaredUnits) {
  const studio = el.querySelector('[data-wf-studio]');
  if (!studio) return;
  const scope = (wf && wf.primaryScope) || 'global';
  let baseRv = Number((wf && wf.primaryRv) || 0);
  const cfg = defaultLoopSpec(usedName, wf && wf.spec);

  const readFormIntoCfg = () => {
    studio.querySelectorAll('[data-cfg]').forEach((inp) => {
      const k = inp.getAttribute('data-cfg');
      if (inp.type === 'checkbox') cfg[k] = Boolean(inp.checked);
      else cfg[k] = inp.value;
    });
    const conds = [];
    studio.querySelectorAll('[data-wf-cond-row]').forEach((row) => {
      const idx = row.getAttribute('data-wf-cond-row');
      conds.push({
        id: 'cond-' + (conds.length + 1),
        required: Boolean(row.querySelector(`[data-cond-req="${idx}"]`)?.checked),
        kind: row.querySelector(`[data-cond-kind="${idx}"]`)?.value || 'code',
        title: row.querySelector(`[data-cond-title="${idx}"]`)?.value || '',
        command: row.querySelector(`[data-cond-cmd="${idx}"]`)?.value || '',
      });
    });
    cfg.conditions = conds;
    const acts = [];
    studio.querySelectorAll('[data-wf-act-row]').forEach((row) => {
      const idx = row.getAttribute('data-wf-act-row');
      acts.push({
        id: 'act-' + (acts.length + 1),
        enabled: Boolean(row.querySelector(`[data-act-en="${idx}"]`)?.checked),
        kind: row.querySelector(`[data-act-kind="${idx}"]`)?.value || 'doc-lifecycle',
        targetDocType: 'BugDoc',
        action: row.querySelector(`[data-act-policy="${idx}"]`)?.value || cfg.bugDocPolicy || 'invalidate',
        title: row.querySelector(`[data-act-title="${idx}"]`)?.value || '',
      });
    });
    cfg.postActions = acts;
  };

  const syncYamlBox = () => {
    readFormIntoCfg();
    const box = studio.querySelector('[data-wf-yaml]');
    if (box) box.value = buildWorkflowYaml(cfg, scope);
  };

  studio.querySelectorAll('[data-cfg]').forEach((inp) => {
    inp.addEventListener('change', syncYamlBox);
  });

  const bindRowDeletes = () => {
    studio.querySelectorAll('[data-cond-del]').forEach((btn) => {
      btn.onclick = () => {
        btn.closest('[data-wf-cond-row]')?.remove();
        syncYamlBox();
      };
    });
    studio.querySelectorAll('[data-act-del]').forEach((btn) => {
      btn.onclick = () => {
        btn.closest('[data-wf-act-row]')?.remove();
        syncYamlBox();
      };
    });
    studio.querySelectorAll('[data-wf-cond-row] input, [data-wf-cond-row] select, [data-wf-act-row] input, [data-wf-act-row] select').forEach((inp) => {
      inp.onchange = syncYamlBox;
    });
  };
  bindRowDeletes();

  studio.querySelector('[data-cond-add]')?.addEventListener('click', () => {
    const list = studio.querySelector('[data-wf-cond-list]');
    if (!list) return;
    const idx = Date.now();
    const div = document.createElement('div');
    div.className = 'mini-row';
    div.setAttribute('data-wf-cond-row', String(idx));
    div.style.cssText = 'display:flex;gap:8px;align-items:center;flex-wrap:wrap';
    div.innerHTML =
      `<input type="checkbox" data-cond-req="${idx}" checked />` +
      `<select class="inp w-110" data-cond-kind="${idx}"><option value="code">code</option><option value="test">test</option><option value="agent">agent</option><option value="probe">probe</option><option value="custom">custom</option></select>` +
      `<input class="inp kit-flex-2 mw-200" data-cond-title="${idx}" value="自定义验收条件"  />` +
      `<input class="inp mono kit-flex-1 mw-160" data-cond-cmd="${idx}" value="connectops-code-audit/audit"  />` +
      `<button type="button" class="btn tiny mute" data-cond-del="${idx}">删除</button>`;
    list.appendChild(div);
    bindRowDeletes();
    syncYamlBox();
  });

  studio.querySelector('[data-act-add]')?.addEventListener('click', () => {
    const list = studio.querySelector('[data-wf-act-list]');
    if (!list) return;
    const idx = Date.now();
    const div = document.createElement('div');
    div.className = 'mini-row';
    div.setAttribute('data-wf-act-row', String(idx));
    div.style.cssText = 'display:flex;gap:8px;align-items:center;flex-wrap:wrap';
    div.innerHTML =
      `<input type="checkbox" data-act-en="${idx}" checked />` +
      `<select class="inp w-140" data-act-kind="${idx}"><option value="doc-lifecycle">doc-lifecycle</option><option value="status-writeback">status-writeback</option><option value="notify">notify</option><option value="custom">custom</option></select>` +
      `<select class="inp w-170" data-act-policy="${idx}"><option value="invalidate">标记失效 (invalidate)</option><option value="delete">删除文档 (delete)</option><option value="keep">保留不删除 (keep)</option></select>` +
      `<input class="inp kit-flex-2 mw-220" data-act-title="${idx}" value="临时 BugDoc 收尾动作"  />` +
      `<button type="button" class="btn tiny mute" data-act-del="${idx}">删除动作</button>`;
    list.appendChild(div);
    bindRowDeletes();
    syncYamlBox();
  });

  studio.querySelector('[data-wf-sync-yaml]')?.addEventListener('click', syncYamlBox);

  const units = nodeUnitOptions(declaredUnits);
  const editor = studio.querySelector('[data-node-editor]');
  const repaintNodeSurfaces = () => {
    /* 设计表行集与相位链图重渲染（行/节点盒点击重新绑定） */
    const tbl = studio.querySelector('[data-node-tbody]');
    if (tbl) tbl.innerHTML = (cfg.phases || []).map((n, i) => nodeRowHtml(n, i, cfg.provider)).join('');
    const graph = studio.querySelector('[data-node-graph]');
    if (graph) graph.innerHTML = wfGraphHtml(cfg.phases, cfg.transitions);
    bindRowClicks();
  };
  const editNode = (idx, initial) => {
    if (idx < 0) return;
    const box = studio.querySelector('[data-wf-yaml]');
    // 以当前 YAML 为基准。只改一个节点时，保留手写字段和其它工作流配置。
    const source = box.value;
    let doc;
    try {
      doc = yaml.load(source, { schema: yaml.JSON_SCHEMA });
    } catch (err) {
      editor.textContent = err.message;
      return;
    }
    const phases = doc?.spec?.phases;
    if (!Array.isArray(phases) || phases.length !== cfg.phases.length ||
        (!initial && phaseName(phases[idx]) !== phaseName(cfg.phases[idx]))) {
      editor.textContent = tr('节点列表已变化，请先检查 YAML。');
      return;
    }
    const node = initial || (typeof phases[idx] === 'string'
      ? { name: phases[idx], phase: phases[idx], title: '' } : phases[idx]);
    const commit = draft => {
      if (source !== box.value) {
        editor.querySelector('[role=alert]').textContent = tr('配置已变化，请重新打开节点。');
        return false;
      }
      try {
        if (draft && JSON.stringify(draft) === JSON.stringify(phases[idx])) return true;
        if (draft) phases[idx] = draft;
        else phases.splice(idx, 1);
        box.value = yaml.dump(doc, { lineWidth: -1, noRefs: true });
        cfg.phases = phases;
      } catch (err) {
        editor.querySelector('[role=alert]').textContent = err.message;
        return false;
      }
      repaintNodeSurfaces();
      return true;
    };
    editWorkflowNode(editor, { node: node.unit === 'session' ? { ...node, unit: 'agent' } : node, units, provider: cfg.provider, save: commit,
      remove: idx < cfg.phases.length ? () => commit(null) : null });
  };
  const bindRowClicks = () => {
    studio.querySelectorAll('[data-node-edit]').forEach((row, idx) => {
      row.onclick = event => {
        if (!event.target.closest('[data-open-provider], [data-open-conn]')) editNode(idx);
      };
    });
    studio.querySelectorAll('[data-graph-node]').forEach(box => {
      box.onclick = () => editNode(cfg.phases.findIndex(n => phaseName(n) === box.getAttribute('data-graph-node')));
    });
    bindWfGraphHover(studio);
  };
  const addNode = studio.querySelector('[data-node-add]');
  addNode.disabled = !units.length;
  addNode.addEventListener('click', () => {
    const unit = units.includes('connectops') ? 'connectops' : units[0];
    editNode(cfg.phases.length, { name: 'node-' + (cfg.phases.length + 1), phase: 'Idle', title: tr('新节点'), unit });
  });
  bindRowClicks();

  // 拉出日志收集 ConnectorOps 代码开发/编辑任务
  studio.querySelector('[data-develop-collector]')?.addEventListener('click', async () => {
    readFormIntoCfg();
    const connName = String(cfg.collectorConnector || 'connectops-log-collector').trim();
    const opName = String(cfg.collectorOp || 'collect-logs').trim();
    const msg = studio.querySelector('[data-wf-save-msg]');
    if (msg) msg.textContent = tr('正在检查/生成 ConnectorOps 骨架并拉出代码开发任务…');
    const existing = await ctx.api.object('ConnectorOps', 'global', connName);
    if (!existing.ok) {
      const connYaml = `apiVersion: core/v1\nkind: ConnectorOps\nmetadata:\n  name: ${connName}\n  scope: global\nspec:\n  workservice: workflow-engine\n  workflow: ${usedName}\n  provider: ${cfg.provider || 'openai-default'}\n  llm:\n    provider: ${cfg.provider || 'openai-default'}\n    tier: low\n    model: "flash-tier"\n  ops: [${opName}]\n  config:\n    query: ${JSON.stringify(cfg.collectorQuery || 'level>=warn')}\n    services: ${JSON.stringify(cfg.logServices || 'self-recursive-core')}\n`;
      await ctx.api.apply({ kind: 'ConnectorOps', scope: 'global', name: connName, resourceVersion: 0, content: connYaml, fieldManager: 'console:workflow-studio', reasonRef: 'develop-collector:' + connName });
    }
    if (msg) msg.innerHTML = esc(tr('已就绪 ConnectorOps/global/' + connName + ' —— ')) + chipGo(tr('打开 ConnectorOps 编辑器开发算子'), docRoute('ConnectorOps', 'global', connName), 'acc', true);
  });

  // 保存并 Apply Workflow 配置
  studio.querySelector('[data-wf-save]')?.addEventListener('click', async () => {
    const yamlBox = studio.querySelector('[data-wf-yaml]');
    const content = yamlBox ? yamlBox.value : buildWorkflowYaml(cfg, scope);
    const msg = studio.querySelector('[data-wf-save-msg]');
    if (msg) msg.textContent = tr('正在 Apply 工作流配置…');
    let rv = baseRv;
    const cur = await ctx.api.object('Workflow', scope, usedName);
    if (cur.ok && cur.data && cur.data.resourceVersion != null) rv = Number(cur.data.resourceVersion) || 0;
    const res = await ctx.api.apply({
      kind: 'Workflow', scope, name: usedName, resourceVersion: rv,
      content, fieldManager: 'console:workflow-studio', reasonRef: 'workflow-config:' + usedName,
    });
    if (!res.ok) {
      if (msg) msg.textContent = tr('Apply 失败：') + String(res.error || res.status);
      return;
    }
    baseRv = Number(res.data && res.data.rv) || (rv + 1);
    if (msg) msg.textContent = tr('已保存并 Apply 生效（rv=' + baseRv + '）');
    if (typeof onSaved === 'function') onSaved();
  });

  // 设计表行会重绘，委托到随弹窗移动的 studio。
  studio.addEventListener('click', event => {
    const provider = event.target.closest('[data-open-provider]');
    if (provider) openProviderDrawer(studio, ctx, provider.dataset.openProvider || 'openai-default');
    const connector = event.target.closest('[data-open-conn]')?.dataset.openConn;
    if (connector && ctx.router) ctx.router.go(docRoute('ConnectorOps', 'global', connector));
  });
}

/** Provider 点击即配抽屉（#250：先选 kind；openai=账号/密钥/BaseUrl/模型档位+额外请求头，network=代理/DNS/镜像源） */

/** `k: v` 多行文本 → Provider YAML 的 config.headers 段（#251；空=不写该键，向后兼容）。 */
function headersYaml(text) {
  const rows = String(text || '').split('\n').map((l) => l.trim()).filter(Boolean);
  if (!rows.length) return '';
  return '    headers:\n' + rows.map((l) => {
    const i = l.indexOf(':');
    if (i <= 0) return '';
    const k = l.slice(0, i).trim();
    const v = l.slice(i + 1).trim();
    return '      ' + k + ': ' + JSON.stringify(v);
  }).filter(Boolean).join('\n') + '\n';
}
export async function openProviderDrawer(el, ctx, providerName = 'openai-default') {
  const slot = el.querySelector('[data-provider-drawer]');
  if (!slot) return;
  slot.innerHTML = `<div class="card kx-border-1px-solid-var-ds-accent"><div class="card-h"><span class="h-title">${esc(tr('Provider 配置'))}</span></div><div class="card-b"><div class="small faint">${esc(tr('正在读取 Provider (' + providerName + ') 配置…'))}</div></div></div>`;
  const res = await ctx.api.object('Provider', 'global', providerName);
  const rv = (res.ok && res.data && res.data.resourceVersion != null) ? Number(res.data.resourceVersion) : 0;
  const raw = (res.ok && res.data && res.data.content) ? String(res.data.content) : '';
  const extract = (re, def) => { const m = raw.match(re); return m ? m[1].trim().replace(/^["']|["']$/g, '') : def; };
  const account = extract(/account:\s*([^\n#]+)/, 'magpie-openai-gateway');
  const secretSrc = extract(/source:\s*([^\n}#]+)/, 'secret:llm/magpie-gateway-key');
  const baseUrl = extract(/baseUrl:\s*([^\n#]+)/, 'https://magpie.ListenAll.cn/v1');
  const lowModel = extract(/low:\s*([^\n}#]+)/, 'flash-tier');
  const stdModel = extract(/standard:\s*([^\n}#]+)/, 'standard-tier');
  const highModel = extract(/high:\s*([^\n}#]+)/, 'reasoning-tier');
  const kind = providerKindOf(raw) === 'network' ? 'network' : 'openai';
  const net = networkFieldsOf(raw);
  const fld = (label, key, value, hint) => `<div><div class="small faint">${esc(tr(label))}</div>` +
    `<input class="inp mono w-100" data-prov="${key}" value="${esc(String(value == null ? '' : value))}"  />` +
    (hint ? `<div class="small faint">${esc(tr(hint))}</div>` : '') + '</div>';
  /* issue #251：自定义请求头（每行 `k: v`；opencode Go 端点要 x-opencode-session 这种）。 */
  const headersText = (() => {
    const m = raw.match(/headers:\s*\n((?:\s{4,}[^\n]+\n?)+)/);
    if (!m) return '';
    return m[1].split('\n').map((l) => l.trim()).filter(Boolean)
      .map((l) => l.replace(/:\s*/, ': ').replace(/^["']|["']$/g, '')).join('\n');
  })();

  slot.innerHTML = `
  <div class="card kx-border-1px-solid-var-ds-accent kx-margin-bottom-14px">
    <div class="card-h">
      <span class="h-title">${esc(tr('Provider 配置面板'))} · <span class="mono">${esc(providerName)}</span> (rv=${rv})</span>
      <button type="button" class="btn tiny mute" data-prov-close>${esc(tr('收起'))}</button>
    </div>
    <div class="card-b">
      <div  class="kx-display-grid kx-grid-template-columns-repeat-auto-fit-minmax-220px-1fr kx-gap-10px kx-margin-bottom-10px">
        <div>
          <div class="small faint">${esc(tr('Provider 类型 (spec.kind)'))}</div>
          <select class="inp w-100" data-prov-kind >
            <option value="openai"${kind === 'openai' ? ' selected' : ''}>openai（大模型账号包）</option>
            <option value="network"${kind === 'network' ? ' selected' : ''}>network（网络出口：代理/DNS/镜像源）</option>
          </select>
        </div>
      </div>
      <div data-prov-openai ${kind === 'network' ? 'hidden' : ''}>
        <div class="small faint mb-2">${esc(tr('所有 Session、ConnectorOps 与 Workflow 节点默认绑定此 OpenAIProvider。支持按任务智商要求分级路由：重复性/日志过滤任务用低智商轻量模型（low），常规开发用标准模型（standard），架构设计与复杂根因诊断用高智商推理模型（high）。'))}</div>
        <div class="kit-grid-auto">
          ${fld('账号标识 (auth.account)', 'account', account)}
          ${fld('密钥引用 (auth.secret.source)', 'secretSrc', secretSrc)}
          ${fld('OpenAI 兼容 Base 地址 (config.baseUrl)', 'baseUrl', baseUrl)}
        </div>
        <div class="kit-grid-auto mt-25">
          ${fld('Low 档模型（重复性任务/日志收集/代码审核算子）', 'lowModel', lowModel)}
          ${fld('Standard 档模型（Doc Apply/常规开发算子）', 'stdModel', stdModel)}
          ${fld('High 档模型（架构设计/Agent 判断/自动审批/核心研发）', 'highModel', highModel)}
        </div>
      </div>
      <div class="mt-25"  data-prov-headers>
        <div class="small faint">${esc(tr('额外请求头（每行 k: v；值可写 env:NAME / secret:NAME 引用；Authorization 由密钥引用生成）'))}</div>
        <textarea class="inp mono w-100" data-prov="headers" rows="2" spellcheck="false">${esc(headersText)}</textarea>
      </div>
      <div data-prov-network ${kind === 'network' ? '' : 'hidden'}>
        <div class="small faint mb-2">${esc(tr('network Provider=全局网络出口。新建安装任务时安装容器自动注入 HTTP_PROXY / HTTPS_PROXY / NO_PROXY；镜像源字段供安装器拉镜像/装依赖使用。'))}</div>
        <div class="kit-grid-auto">
          ${fld('HTTP 代理 (config.proxy.http)', 'proxyHttp', net.proxyHttp, '如 http://127.0.0.1:7890（宿主 mihomo）')}
          ${fld('HTTPS 代理 (config.proxy.https)', 'proxyHttps', net.proxyHttps)}
          ${fld('NO_PROXY（逗号分隔）', 'noProxy', net.noProxy.join(','))}
          ${fld('DNS servers（逗号分隔）', 'dnsServers', net.dnsServers.join(','))}
        </div>
        <div class="kit-grid-auto mt-25">
          ${fld('Docker registry mirror', 'dockerRegistry', net.dockerRegistry)}
          ${fld('npm registry', 'npm', net.npm)}
          ${fld('Go module proxy', 'go', net.go)}
          ${fld('apt mirror', 'apt', net.apt)}
        </div>
        <div class="mt-2">
          <button type="button" class="btn btn-secondary sm" data-prov-mihomo>${esc(tr('用宿主 mihomo（127.0.0.1:7890）'))}</button>
        </div>
      </div>
      <div class="mt-25 d-flex gap-3 align-items-center flex-wrap">
        <button type="button" class="btn btn-primary" data-prov-save>${esc(tr('保存并 Apply Provider'))}</button>
        ${chipGo(tr('在对象编辑器中查看 YAML'), docRoute('Provider', 'global', providerName), 'mute', true)}
        <span class="small faint" data-prov-msg></span>
      </div>
    </div>
  </div>`;

  const kindSel = slot.querySelector('[data-prov-kind]');
  kindSel?.addEventListener('change', () => {
    const netMode = kindSel.value === 'network';
    const openaiBox = slot.querySelector('[data-prov-openai]');
    const netBox = slot.querySelector('[data-prov-network]');
    if (openaiBox) openaiBox.hidden = netMode;
    if (netBox) netBox.hidden = !netMode;
    const hb = slot.querySelector('[data-prov-headers]');
    if (hb) hb.hidden = netMode;
  });
  slot.querySelector('[data-prov-mihomo]')?.addEventListener('click', () => {
    const set = (k, v) => { const n = slot.querySelector(`[data-prov="${k}"]`); if (n) n.value = v; };
    set('proxyHttp', MIHOMO_PROXY);
    set('proxyHttps', MIHOMO_PROXY);
    set('noProxy', DEFAULT_NO_PROXY.join(','));
  });
  slot.querySelector('[data-prov-close]')?.addEventListener('click', () => { slot.innerHTML = ''; });
  slot.querySelector('[data-prov-save]')?.addEventListener('click', async () => {
    const val = (k) => slot.querySelector(`[data-prov="${k}"]`)?.value.trim() || '';
    const selected = (slot.querySelector('[data-prov-kind]') || {}).value || 'openai';
    let yamlContent;
    if (selected === 'network') {
      yamlContent = networkProviderYaml(providerName, {
        proxyHttp: val('proxyHttp'), proxyHttps: val('proxyHttps'), noProxy: listOf(val('noProxy')),
        dnsServers: listOf(val('dnsServers')), dockerRegistry: val('dockerRegistry'),
        npm: val('npm'), go: val('go'), apt: val('apt'),
      });
    } else {
      yamlContent = `apiVersion: core/v1
kind: Provider
metadata:
  name: ${providerName}
  scope: global
spec:
  kind: openai
  trustLevel: trusted
  auth:
    scheme: bearer
    account: ${JSON.stringify(val('account') || 'magpie-openai-gateway')}
    secret:
      source: ${JSON.stringify(val('secretSrc') || 'secret:llm/magpie-gateway-key')}
      rotation: manual
  config:
    baseUrl: ${JSON.stringify(val('baseUrl') || 'https://magpie.ListenAll.cn/v1')}
    defaultModel: ${JSON.stringify(val('highModel') || 'reasoning-tier')}
    models: [${JSON.stringify(val('lowModel'))}, ${JSON.stringify(val('stdModel'))}, ${JSON.stringify(val('highModel'))}]
    modelTiers:
      low: ${JSON.stringify(val('lowModel') || 'flash-tier')}
      standard: ${JSON.stringify(val('stdModel') || 'standard-tier')}
      high: ${JSON.stringify(val('highModel') || 'reasoning-tier')}
    ${headersYaml(val('headers'))}taskModelMapping:
      connectops-log-collector: ${JSON.stringify(val('lowModel') || 'flash-tier')}
      connectops-code-audit: ${JSON.stringify(val('lowModel') || 'flash-tier')}
      connectops-deploy: ${JSON.stringify(val('lowModel') || 'flash-tier')}
      doc-apply: ${JSON.stringify(val('stdModel') || 'standard-tier')}
      agent-judge: ${JSON.stringify(val('highModel') || 'reasoning-tier')}
      approval-gate: ${JSON.stringify(val('highModel') || 'reasoning-tier')}
      connectops-developer: ${JSON.stringify(val('highModel') || 'reasoning-tier')}
`;
    }
    const msg = slot.querySelector('[data-prov-msg]');
    if (msg) msg.textContent = tr('正在 Apply Provider…');
    const r = await ctx.api.apply({
      kind: 'Provider', scope: 'global', name: providerName, resourceVersion: rv,
      content: yamlContent, fieldManager: 'console:provider-drawer', reasonRef: 'provider-drawer:' + providerName,
    });
    if (msg) msg.textContent = r.ok ? tr('Provider 已保存生效 (rv=' + (r.data && r.data.rv) + ')') : (tr('保存失败：') + String(r.error || r.status));
  });
}
