import { html, useEffect, useState } from '../../core/lib.js';
import { t, locale } from '../../core/i18n.js';
import { get, post } from '../../core/api.js';
import { ListPick } from '../../ui/listpick.js';
import { toast } from '../../ui/dialog.js';
import { PythonParams, useVllm } from '../settings/vllm.js';

const endpoint = '/api/discussions/model-settings';
const copy = name => t(['inspector', 'model_settings', name].join('.'));

function ManagedModelSettings({ kind, model }) {
  const [open, setOpen] = useState(false);
  const engine = useVllm(kind);
  return html`<button class="btn sm" onClick=${() => setOpen(true)}>${t('engines.configure')}</button>
    ${open && html`<${PythonParams} kind=${kind} model=${model} onClose=${() => setOpen(false)} onStart=${engine.start} basicOnly />`}`;
}

export function ModelSettings({ session, model, context, kind, managed, busy, catalog, summary = true }) {
  const [settings, setSettings] = useState(null);
  const [values, setValues] = useState({});
  const [saved, setSaved] = useState({});
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState(false);
  const [attempt, retry] = useState(0);
  const url = endpoint + (session ? '?id=' + encodeURIComponent(session.id) : '?model=' + encodeURIComponent(model || ''));
  useEffect(() => {
    const controller = new AbortController();
    setSettings(null); setValues({}); setSaved({}); setError(false);
    get(url, { signal: controller.signal })
      .then(r => {
        if (controller.signal.aborted) return;
        if (!r.ok) { setError(true); return; }
        const current = Object.fromEntries((r.controls || []).map(p => [p.key, r.values?.[p.key] || '']));
        setSettings(r); setValues(current); setSaved(current);
      }).catch(() => { if (!controller.signal.aborted) setError(true); });
    return () => controller.abort();
  }, [url, session?.model, session?.endpoint, session?.provider_id, catalog, attempt]);

  if (!settings) return error ? html`<p class="note" role="alert">${copy('unavailable')} <button class="btn sm" onClick=${() => retry(attempt + 1)}>${t('access.retry')}</button></p>`
    : html`<div class="skeleton" aria-hidden="true" style="height:48px"></div>`;
  const editableRuntime = !session && managed === kind && ['vllm', 'sglang'].includes(kind);
  const specs = settings.controls || [];
  const window = settings.context || context;
  const features = settings.features || {};
  const edit = (p, value) => setValues({ ...values, [p.key]: value });
  const dirty = specs.some(p => values[p.key] !== saved[p.key]);
  const save = async e => {
    e.preventDefault();
    setSaving(true);
    const result = await post(endpoint, {
      id: session.id, provider_id: session.provider_id, endpoint: session.endpoint, model: session.model,
      values: Object.fromEntries(Object.entries(values).filter(([, value]) => value !== '')),
    }).catch(() => null);
    setSaving(false);
    if (!result?.ok) return toast(copy('save_error'), 'err');
    setSaved(values);
    toast(copy('saved'));
  };
  const featuresShown = [['reasoning', features.reasoning], ['tools', features.tools], ['vision', !session && features.vision]];
  return html`<div class="prows discussion-model-settings">
    ${summary && window > 0 && html`<div class="kv"><span>${copy('context')}</span><span>${window.toLocaleString(locale())} ${copy('tokens')}</span></div>`}
    ${summary && featuresShown.filter(([, shown]) => shown).map(([key]) => html`<div class="kv" key=${key}><span>${copy(key)}</span><span>${copy('reported')}</span></div>`)}
    ${specs.length && session ? html`<form class="prows" onSubmit=${save}>
      ${specs.map(p => {
        const label = copy(p.key);
        return html`<div class="prow" key=${p.key}><div class="prow-l"><span>${label}</span></div><div class="prow-c">
          ${p.choices ? html`<${ListPick} class="sm" label=${label} value=${values[p.key]} onChange=${v => edit(p, v)} disabled=${busy || saving}
            options=${[{ value: '', label: copy('default') }, ...p.choices.map(v => ({ value: v, label: copy('effort.' + v) }))]} />`
            : html`<input class="input sm num" aria-label=${label} type="number" min=${p.min ?? 0} max=${p.max} step=${p.step === 1 ? 1 : 'any'} placeholder=${copy('default')}
                value=${values[p.key]} disabled=${busy || saving} onInput=${e => edit(p, e.target.value)} />`}
        </div></div>`;
      })}
      <button class="btn primary" disabled=${busy || saving || !dirty} type="submit">${copy('save')}</button>
    </form>` : !editableRuntime && html`<p class="note">${copy(session ? 'cloud_no_controls' : managed ? 'managed_controls' : 'linked_controls')}</p>`}
    ${editableRuntime ? html`<${ManagedModelSettings} kind=${kind} model=${model} />` : !session && html`<a class="btn sm" href=${managed && ['vllm', 'sglang'].includes(kind) ? '#/local' : '#/engines'}>
      ${t(managed && ['vllm', 'sglang'].includes(kind) ? 'local.page.bibliotheque' : 'engines.title')}</a>`}
  </div>`;
}
