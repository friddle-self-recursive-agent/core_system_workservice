import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { btn, select } from '../ui/kit.js';

const names = { met: '已满足', gap: '有缺口', unverified: '待核实' };
export function benchmarkSummary(result) {
  const n = result?.actual?.length;
  if (!n || result.expected?.length !== n) return '';
  const rate = v => v + '/' + n + ' (' + Math.round(100*v/n) + '%)';
  return [tr('判定一致率') + ' ' + rate(result.matched), tr('需求满足度') + ' ' + rate(result.met),
    String(result.model || ''), tr('规则版本') + ' ' + String(result.rulesHash || '').slice(0,8)].join(' · ');
}

export function attachChatBenchmark(panel, ctx, sid, review) {
  if (!review.items?.length) return;
  const previous = review.benchmarks?.[0];
  const box = document.createElement('details');
  box.innerHTML = '<summary>' + esc(tr('与 DSH 基准对比')) + '</summary>' +
    '<p class="small">' + esc(tr('按同一份需求在 DSH 的验收结论逐项选择。复跑只读会话记录并按当前规则重新判定，不执行操作。')) + '</p>' +
    review.items.map((item,i) => '<p><label>' + esc(item.requirement) + ' ' +
      select({name:'baseline',options:[{value:'',label:tr('请选择 DSH 结论')},
        ...Object.entries(names).map(([value,label])=>({value,label:tr(label),selected:previous?.expected[i]===value}))]}) +
      '</label> <span data-chat-comparison></span></p>').join('') +
    btn('用当前规则复跑',{attrs:'data-chat-benchmark disabled'}) +
    '<p role="status" class="small"></p>';
  panel.appendChild(box);
  const button = box.querySelector('button');
  const fields = Array.from(box.querySelectorAll('select'));
  const status = box.querySelector('[role=status]');
  const show = (result) => {
    status.textContent = benchmarkSummary(result);
    box.querySelectorAll('[data-chat-comparison]').forEach((el,i)=>{
      el.textContent = result ? tr('Chat') + ' · ' + tr(names[result.actual[i]]) : '';
    });
  };
  const enable = () => { button.disabled = fields.some(f => !f.value || f.disabled); };
  show(previous);
  enable();
  box.addEventListener('change', () => { show(null); enable(); });
  button.addEventListener('click', async () => {
    if (button.disabled) return;
    fields.forEach(f => { f.disabled = true; });
    enable();
    status.textContent = tr('正在复跑…');
    try {
      const reply = await ctx.api.request('v1/chat/sessions/' + encodeURIComponent(sid) + '/review/benchmark',
        {method:'POST',timeout:125000,body:{throughSeq:review.throughSeq,expected:fields.map(f=>f.value)}});
      if (!box.isConnected) return;
      if (reply?.ok) show(reply.data);
      else status.textContent = reply?.data?.error || tr('复跑未完成，本次不计分');
    } catch {
      status.textContent = tr('复跑未完成，本次不计分');
    } finally {
      fields.forEach(f => { f.disabled = false; });
      enable();
    }
  });
}
