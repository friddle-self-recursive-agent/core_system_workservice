import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listRoute } from '../core/paged-list.js';
import { tagRoute } from './chips.js';

const t = label => esc(tr(label));
const score = value => {
  if (typeof value !== 'number' && !(typeof value === 'string' && /^\d+$/.test(value.trim()))) return null;
  const n=Number(value);
  return Number.isInteger(n) && n>=0 && n<=100 ? n : null;
};

function tagRows(raw) {
  if (Array.isArray(raw)) return raw;
  if (!raw || typeof raw!=='object') return [];
  return Object.entries(raw).flatMap(([type,items]) => [items].flat().map(tag => ({tag,type})));
}

function tagOf(value) {
  if (typeof value==='string') {
    const pos=value.indexOf(':');
    return pos>0 ? {type:value.slice(0,pos).trim(),tag:value.slice(pos+1).trim()} : {type:'',tag:value.trim()};
  }
  if (typeof value?.tag!=='string') return null;
  return {tag:value.tag.trim(),type:String(value.tag_type||value.tagType||value.type||'').trim(),relevance:score(value.relevance)};
}

export const tagKey = ({tag,type})=>type ? type+':'+tag : tag;

// The first explicit declaration wins. Resolve scores separately so the
// sidecar can supply a missing value without replacing a declared zero.
export function documentMetadata(...sources) {
  const fields=sources.filter(Boolean);
  const collected=new Map();
  let importance=null;
  for (const field of fields) {
    importance??=score(field.importance);
    for(const item of tagRows(field.tags)) {
      const row=tagOf(item);
      if (!row?.tag) continue;
      const key=tagKey(row);
      if(!collected.has(key)) collected.set(key,{type:row.type,tag:row.tag});
    }
  }
  for(const field of fields) {
    const scores=field.tagRelevance || {};
    for(const [key,row] of collected) {
      const n=score(scores[key])??score(scores[row.tag]);
      if(n!=null)row.relevance??=n;
    }
    for(const item of tagRows(field.tags)) {
      const row=tagOf(item);
      if(row?.tag && row.relevance!=null) collected.get(tagKey(row)).relevance??=row.relevance;
    }
  }
  return {tags:[...collected.values()],importance};
}

const tones=['相关性很低','相关性较低','相关性中等','相关性较高','相关性很高'];
export function metadataTagHtml(row, {defaultRelevance, route, compact=false}={}) {
  const value=score(row.relevance)??score(defaultRelevance)??100;
  const level=Math.round(value/25);
  const key=tagKey(row);
  const label=key+' · '+tr(tones[level]);
  const text=(compact||!row.type?'':`<small>${esc(row.type)}</small>`)+esc((compact?'':'#')+row.tag);
  const attrs=`class="metadata-tag" data-heat="${level}" title="${esc(label)}" aria-label="${esc(label)}"`;
  if(route===false)return `<span ${attrs}>${text}</span>`;
  const path=route ? route(key) : tagRoute(key);
  return `<a ${attrs} href="#/${esc(path)}">${text}</a>`;
}

export function documentMetadataHtml(meta, options={}) {
  const {tags,importance}=documentMetadata(meta,options.sidecar);
  if(!tags.length && importance==null && !options.always)return '';
  const route=options.design ? key=>listRoute('designdoc',{tag:key}) : undefined;
  const entries=tags.map(row=>metadataTagHtml(row,{route,defaultRelevance:options.tagRelevanceDefault})).join('');
  return `<details class="document-metadata" data-document-metadata${options.open?' open':''}>
    <summary>${t('元数据（Metadata）')} <span class="faint">(${tags.length})</span></summary>
    <div class="metadata-body">
      <div class="metadata-importance">${t('重要度')} ${importance??t('未标注')}</div>
      <div class="metadata-label">${t('标签')}${tags.length?` <span class="faint">${t('颜色越深，相关性越高')}</span>`:''}</div>
      <div class="mh-tags" data-doc-tags>${entries || t('未标注标签')}</div>
    </div></details>`;
}
