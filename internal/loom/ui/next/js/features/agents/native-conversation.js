import { md } from '../chat/md.js';
import { html, useState, cls } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { Icon } from '../../ui/icons.js';

// Entries carry normalized content; only an explicit click answers a CLI request.
export function ConversationItem({ item, active, answer, busy }) {
  if (item.kind === 'user') {
    return html`<div class="msg-user native-row" data-kind="user" data-mark="user">
      <div class="bubble">${item.text}</div>
    </div>`;
  }
  if (item.kind === 'assistant') {
    return html`<div class="cv-turn msg-ai" data-mark="ai">
      <div class="cv-say md" dangerouslySetInnerHTML=${{ __html: md(item.text) }}></div>
    </div>`;
  }
  if (item.kind === 'request') {
    return html`<${RequestCard} item=${item} active=${active} busy=${busy} answer=${answer} />`;
  }
  if (item.kind === 'tool' && item.details) {
    return html`<details class="cm-tool native-tool">
      <summary><${Icon} n="terminal" /><span class="trunc">${item.title || t('native.tool')}</span>${item.status && html`<small class="muted">${item.status}</small>`}</summary>
      ${item.details.map(d => html`<pre>${d}</pre>`)}
      ${item.output && html`<pre>${item.output}</pre>`}
    </details>`;
  }
  if (item.kind === 'plan' && item.steps?.length) {
    return html`<details class="cm-tool native-plan" open>
      <summary><${Icon} n="list" /><span>${t('native.plan')}</span></summary>
      ${item.text && html`<p class="native-plan-intro">${item.text}</p>`}
      <ol class="native-plan-steps">${item.steps.map(s => html`<li><span>${s.text}</span>${s.status && html` <small class="muted">${s.status}</small>`}</li>`)}</ol>
    </details>`;
  }
  if (['tool', 'plan', 'thought', 'diff', 'usage', 'attachment'].includes(item.kind)) {
    const icon = item.kind === 'diff' ? 'code' : item.kind === 'attachment' ? 'file' : item.kind === 'thought' ? 'sparkles' : 'terminal';
    return html`<details class="cm-tool native-tool">
      <summary><${Icon} n=${icon} /><span>${t(`native.${item.kind}`)}</span></summary>
      <pre>${item.text}</pre>
    </details>`;
  }
  if (item.kind === 'error') {
    return html`<div class="msg-err native-row" data-kind="error"><${Icon} n="alert" /><span>${item.text}</span></div>`;
  }
  return html`<div class="cv-note native-row" data-kind=${item.kind}>${item.text}</div>`;
}

function RequestCard({ item, active, busy, answer }) {
  const [values, setValues] = useState({});
  const change = (id, list) => setValues(prev => ({ ...prev, [id]: list.filter(Boolean) }));
  return html`<section class=${cls('cm-appr native-request', !active && 'resolved')}>
    <div class="cm-appr-h">
      <${Icon} n="lock" />
      <strong>${t('native.request')}</strong>
      ${!active && item.decision && html`<span class="cm-appr-done">${item.options?.find(o => o.id === item.decision)?.label || item.decision}</span>`}
    </div>
    ${item.text && html`<pre class="cm-appr-body">${item.text}</pre>`}
    ${active && item.fields?.map(f => html`<fieldset class="native-req-field" disabled=${busy}>
      <legend>${f.label}</legend>
      ${f.choices?.length && html`<select class="input" multiple=${f.multiple} aria-label=${f.label} onChange=${e => change(f.id, Array.from(e.target.selectedOptions, o => o.value))}>
        <option value=""></option>
        ${f.choices.map(name => html`<option value=${name}>${name}</option>`)}
      </select>`}
      ${(!f.choices?.length || f.other) && html`<input class="input" aria-label=${f.label} type=${f.secret ? 'password' : 'text'} autocomplete="off" onInput=${e => change(f.id, [e.target.value])} />`}
    </fieldset>`)}
    ${active && item.options?.length > 0 && html`<div class="cm-appr-actions">
      ${item.options.map((option, idx) => html`<button type="button"
        class=${cls('btn sm', idx === 0 && 'primary')}
        disabled=${busy} onClick=${() => answer(item.key, option.id, values)}>${option.label}</button>`)}
    </div>`}
  </section>`;
}
