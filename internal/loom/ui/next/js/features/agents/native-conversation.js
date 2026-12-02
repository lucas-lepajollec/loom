import { md } from '../chat/md.js';
import { html, useState } from '../../core/lib.js';
import { t } from '../../core/i18n.js';

// Entries carry normalized content; only an explicit click answers a CLI request.
export function ConversationItem({ item, active, answer, busy }) {
  if (item.kind==='tool' && item.details) return html`<details class="cm-tool"><summary>${item.title || t('native.tool')} <small>${item.status}</small></summary>${item.details.map(d=>html`<pre>${d}</pre>`)}${item.output && html`<pre>${item.output}</pre>`}</details>`;
  if (item.kind==='plan' && item.steps?.length) return html`<section class="native-row"><b>${t('native.plan')}</b><p>${item.text}</p><ol>${item.steps.map(s=>html`<li>${s.text} <small>${s.status}</small></li>`)}</ol></section>`;
  if (['tool', 'plan', 'thought', 'diff', 'usage', 'attachment'].includes(item.kind)) {
    return html`<details class="cm-tool"><summary>${t(`native.${item.kind}`)}</summary><pre>${item.text}</pre></details>`;
  }
  if (item.kind === 'assistant') return html`<div class="cv-say md" dangerouslySetInnerHTML=${{__html:md(item.text)}}></div>`;
  if (item.kind === 'request') return html`<${RequestCard} item=${item} active=${active} busy=${busy} answer=${answer} />`;
  return html`<div class="native-row" data-kind=${item.kind}><small class="muted">${t(`native.${item.kind}`)}</small><div>${item.text}</div></div>`;
}

function RequestCard({item,active,busy,answer}) {
  const [values,setValues]=useState({});
  const change=(id,list)=>setValues(prev=>({...prev,[id]:list.filter(Boolean)}));
  return html`<section class="card"><strong>${t('native.request')}</strong><pre>${item.text}</pre>
    ${!active && item.decision && html`<span>${item.options?.find(o=>o.id===item.decision)?.label || item.decision}</span>`}
    ${active && item.fields?.map(f=>html`<fieldset disabled=${busy}><legend>${f.label}</legend>
      ${f.choices?.length && html`<select class="input" multiple=${f.multiple} aria-label=${f.label} onChange=${e=>change(f.id,Array.from(e.target.selectedOptions,o=>o.value))}><option value=""></option>
        ${f.choices.map(name=>html`<option value=${name}>${name}</option>`)}</select>`}
      ${(!f.choices?.length || f.other) && html`<input class="input" aria-label=${f.label} type=${f.secret?'password':'text'} autocomplete="off" onInput=${e=>change(f.id,[e.target.value])} />`}</fieldset>`)}
    ${active && item.options?.map(option => html`<button class="btn" disabled=${busy} onClick=${() => answer(item.key, option.id, values)}>${option.label}</button>`)}</section>`;
}
