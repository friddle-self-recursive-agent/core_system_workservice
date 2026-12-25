import { btn } from '../ui/kit.js';
import { esc } from '../core/format.js';

const docs = 'https://github.com/friddle-self-recursive-agent/core_system/blob/master/concepts/';
const lessons = {
  concepts: {
    title: '文档怎样变成代码？', hint: '文档 → Scheme → 代码',
    text: '从「每天检查页面」开始。先写清楚检查哪些页面、什么时候算失败、结果发给谁。\n\n文档记录需求和验收条件。Scheme 定义系统承认哪些对象、字段和事件。代码负责校验文档、调度流程、调用工具。\n\n如果只是调整现有检查时间，改支持这个字段的文档即可。要新增一种检查能力，先补充契约，再实现执行逻辑和测试。',
    links: [['浏览文档', '#/designdoc'], ['文档类型', docs+'doctype.md'], ['Scheme 参考', docs+'scheme.md']],
    next: ['demo','workflow'],
  },
  workflow: {
    title: '怎么使用 Workflow？', hint: '从触发条件到执行步骤',
    text: 'Workflow 是一份流程定义。一次具体执行叫 Run。同一个 Workflow 可以有许多次 Run。\n\n1. 打开「Workflow 管理」，选中一个流程，先确认触发条件、输入和使用的连接。\n2. 看「流程步骤」，确认哪些节点要调用外部工具，哪些节点需要人工确认。\n3. 想实际运行时，先核对目标环境和权限，再手动触发。仅查看不会启动任务。',
    links: [['Workflow 管理', '#/workflow-design'], ['Workflow 文档', docs+'workflow.md']],
    next: ['runs','debug'],
  },
  runs: {
    title: '从哪里看运行记录？', hint: '查看 Run 和节点结果',
    text: '打开「Workflow 运行」，选一个流程。上半部分显示定义和步骤，下方列出每次运行。\n\n试试 simple-task。选一条运行记录，看触发来源、当前阶段和各节点输出。如果列表为空，先看相位筛选、是否隐藏了仅判定的运行，以及这个流程是否被触发过。',
    links: [['查看 simple-task', '#/wf/simple-task'], ['全部运行', '#/workflows'], ['事件', '#/events']],
    next: ['debug','demo'],
  },
  demo: {
    title: '带我做一次日常巡检', hint: '练习写需求、验收、排错',
    text: '先试一个只读练习。下面是可复制到首页对话的例子，会要求先给方案。\n\n“每天早上九点检查首页和登录页。记录响应时间、首个失败步骤和截图。先给出需要的连接和验收清单，等待我确认后再执行。”\n\n在文档里找已有检查规则，在 Workflow 管理里找巡检流程。如果还没安装，打开设置向导，将上面这句话作为目标，再填写站点数量。确认安装前可以更改选择。',
    links: [['去首页对话', '#/home'], ['查看 Workflow 声明', '#/docs?kind=Workflow'], ['设置向导', '#/setup']],
    next: ['runs','approval'],
  },
  debug: {
    title: '运行失败怎么查？', hint: '用一次运行定位问题',
    text: '例子里巡检没有发出报告。先找当天的 Run，沿时间线定位第一个失败或等待的节点。没有 Run 就查触发事件，有 Run 则看节点输出和关联会话。\n\n如果停在人工确认，去「人机协同」看待办。如果是连接失败，先核对账号和连接权限。重试前检查已经成功的步骤，避免重复发信或部署。',
    links: [['查看运行', '#/workflows'], ['查事件', '#/events'], ['查看连接', '#/connectors']],
    next: ['approval','concepts'],
  },
  approval: {
    title: '如何检查一条提案？', hint: '核对原文、变更与结果',
    text: '打开「人机协同」，选择待审项，检查提案范围、目标对象和具体变更。查看原文不会做出判定。\n\n确认后再选择批准或驳回。随后到「已决记录」核对结果。若对象版本已经变化，先刷新并重新检查变更。',
    links: [['打开人机协同', '#/approvals'], ['提案文档', docs+'proposal.md']],
    next: ['workflow','demo'],
  },
  setup: {
    title: '怎么连接模型和安装插件？', hint: '先验证，再安装',
    text: '选择提供商并填入 API Key。列表里没有你的服务商？选择「自定义」填写 HTTPS 地址。点「获取模型」或手填名称。验证后选择默认 Agent。DSH 是默认项，Codex 等 CLI 另需执行账号。JEV 可跳过。\n\n验证并初始化 Scheme 后，告诉我目标和规模。我会从 fio_market 找出可用 Workflow 和插件。只在确认安装的专用表单里填写账号信息。',
    links: [['打开设置向导', '#/setup'], ['导入现有项目', '#/chat/guide']],
    next: ['concepts','workflow'],
  },
};
const first = ['concepts','workflow','runs','demo'];
export function findLesson(text) {
  return [
    [/失败|排查|报错|诊断|调试|卡住|重试|异常|debug/i, 'debug'],
    [/审批|提案|人机|批准|驳回|proposal/i, 'approval'],
    [/安装|插件|配置|模型|密钥|setup|key|JEV/i, 'setup'],
    [/运行|历史|查看|记录|进度|节点|run/i, 'runs'],
    [/举例|案例|例子|示例|demo|巡检|练习/i, 'demo'],
    [/workflow|工作流|流程|触发/i, 'workflow'],
    [/文档|代码|概念|scheme|schema|入门/i, 'concepts'],
  ].find(([pattern]) => pattern.test(text))?.[1];
}

export const guideMark = '<span class="fg-mark" aria-hidden="true"><svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="m12 2 2.5 7.5L22 12l-7.5 2.5L12 22l-2.5-7.5L2 12l7.5-2.5Z"/></svg></span>';
export const bubble = (value, user=false) => `<div class="fg-bubble${user?' fg-mine':''}">${user?'':guideMark}<div>${esc(value)}</div></div>`;
export const composer = (placeholder) => `<form class="fg-compose"><input class="inp" name="text" aria-label="${placeholder}" placeholder="${placeholder}" maxlength="620" required autocomplete="off">${btn('↑',{type:'submit',variant:'primary',sm:false,attrs:'aria-label="发送"'})}</form>`;

export function render(el,ctx) {
  el.innerHTML = `<section class="fg-page">
    <header class="fg-top"><h1>使用指南</h1><a href="#/setup">设置向导</a></header>
    <div class="fg-feed" role="log"></div><div class="fg-bottom">${composer('想了解什么？例如，怎么查失败的运行？')}
    <small>点击示例只会讲解。自由提问会优先使用已连接的模型，请勿输入密钥。</small></div></section>`;
  const feed=el.querySelector('.fg-feed');
  const form=el.querySelector('form');
  const input=form.elements.text;
  let last='', busy=false;
  const choices=(ids, initial=false) => `<div class="fg-topics${initial?' fg-initial':''}">${ids.map(id=>`<button type="button" class="btn btn-secondary" data-lesson="${id}"><span>${lessons[id].title}${initial?`<small>${lessons[id].hint}</small>`:''}</span><span aria-hidden="true">↗</span></button>`).join('')}</div>`;
  function showNext(ids){
    feed.insertAdjacentHTML('beforeend',choices([...new Set([...ids, ...first])].filter(id=>id!==last).slice(0,3)));
    feed.scrollTop=feed.scrollHeight;
  }
  function start(){
    last='';
    feed.innerHTML=`<div class="fg-welcome">${guideMark}<h2>想先学会哪一步？</h2><p>我可以带你读懂一份文档，或一起看一次工作流是怎么运行的。</p>${choices(first,true)}</div>`;
  }
  async function answer(question,topic){
    if (!question||busy) return;
    busy=true;
    feed.querySelector('.fg-topics')?.remove();
    feed.querySelector('.fg-welcome')?.remove();
    feed.insertAdjacentHTML('beforeend',bubble(question,true));
    const key=topic||findLesson(question)||last||'concepts';
    const lesson=lessons[key];
    let response='';
    if(!topic){
      form.querySelector('button').disabled=true;
      feed.insertAdjacentHTML('beforeend','<p class="fg-thinking">正在查阅使用说明…</p>');
      feed.scrollTop=feed.scrollHeight;
      try {
        const res=await ctx.api.request('v1/chat/guide/setup',{method:'POST', body:{action:'teach',goal:question,scale:last},timeout:45000,signal:ctx.signal});
        if(res.ok) response=res.data?.text;
      }catch { /* Built-in lessons work without a model. */ }
      if(ctx.signal?.aborted) return;
      feed.querySelector('.fg-thinking')?.remove();
      form.querySelector('button').disabled=false;
    }
    last=key;
    feed.insertAdjacentHTML('beforeend', bubble(response || (topic?'':'当前使用内置指南。\n\n')+lesson.text)+
      `<div class="fg-links">${lesson.links.map(([label,url])=>`<a href="${url}"${url.startsWith('https:')?' target="_blank" rel="noopener noreferrer"':''}>${label} ↗</a>`).join('')}</div>`);
    showNext(lesson.next);
    busy=false;
    input.focus({preventScroll:true});
  }
  feed.addEventListener('click',e=>{
    const id=e.target.closest('[data-lesson]')?.dataset.lesson;
    if(lessons[id]) void answer(lessons[id].title,id);
  });
  form.addEventListener('submit',e=>{
    e.preventDefault();
    if(!busy&&input.value.trim()){void answer(input.value.trim());input.value='';}
  });
  start();
}
