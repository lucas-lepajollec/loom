// Harness model distribution: expose Loom's OpenAI-compatible models inside
// compatible agent CLIs installed on this machine (OpenCode, Pi, ...).
import { t } from '../../core/i18n.js';
import { html, useState, useEffect, cls } from '../../core/lib.js';
import { get, post, onChanged } from '../../core/api.js';
import { Switch } from '../../ui/controls.js';
import { toast } from '../../ui/dialog.js';
import { CliMark } from '../agents/new-session.js';

const shortPath = p => String(p || '')
  .replace(/^\/home\/[^/]+/, '~')
  .replace(/^\/Users\/[^/]+/, '~');

function HarnessRow({ harness, available, busy, onToggle, onToggleModel, onToggleAutoSync, onRefresh }) {
  const installed = !!harness.installed;
  const enabled = !!harness.enabled;
  const exposed = new Set(harness.models || []);
  const path = shortPath(harness.config_path);
  const canEnable = installed && (enabled || available.length > 0);
  const hasKeyNote = enabled && (harness.key_storage === 'inline' || harness.key_storage === 'file_ref' || harness.key_storage === 'command_ref');

  return html`<div class=${cls('hm-entry', !installed && 'hm-missing')}>
    <div class="models-row hm-head">
      <${CliMark} mode=${harness.id} size="sm" />
      <div class="models-row-main">
        <b>${harness.label}</b>
        <small>${installed ? t('models.harnesses.desc', { path }) : t('models.harnesses.not_installed')}</small>
      </div>
      ${installed && html`<div class="models-actions hm-toggle">
        <span class="hm-switch-label">${t('models.harnesses.use')}</span>
        <${Switch}
          checked=${enabled}
          disabled=${busy || !canEnable}
          label=${`${harness.label}: ${t('models.harnesses.use')}`}
          onChange=${on => onToggle(harness, on)} />
      </div>`}
    </div>
    ${installed && enabled && html`<div class="hm-panel">
      ${available.length > 0
        ? html`<div class="hm-models" role="group" aria-label=${t('models.harnesses.models_label')}>
            ${available.map(m => {
              const checked = exposed.has(m.id);
              return html`<label key=${m.id} class="hm-model">
                <input
                  type="checkbox"
                  checked=${checked}
                  disabled=${busy}
                  onChange=${e => onToggleModel(harness, m.id, e.currentTarget.checked)} />
                <span class="mono trunc">${m.id}</span>
              </label>`;
            })}
          </div>`
        : html`<p class="hm-note">${t('models.harnesses.no_models')}</p>`}
      <div class="hm-foot">
        <label class="hm-sync-opt">
          <input
            type="checkbox"
            checked=${!!harness.auto_sync}
            disabled=${busy}
            onChange=${e => onToggleAutoSync(harness, e.currentTarget.checked)} />
          <span>${t('models.harnesses.auto_sync')}</span>
        </label>
        <button type="button" class="btn sm" disabled=${busy || available.length === 0} onClick=${() => onRefresh(harness)}>
          ${busy ? html`<span class="spinner"></span>` : t('models.harnesses.refresh')}
        </button>
      </div>
      ${!harness.in_sync && available.length > 0 && html`<p class="hm-note">${t('models.harnesses.out_of_sync')}</p>`}
      ${hasKeyNote && html`<p class="hm-note">${harness.key_storage === 'inline' ? t('models.harnesses.key_inline') : t('models.harnesses.key_ref')}</p>`}
    </div>`}
    ${installed && harness.error && html`<p class="hm-note hm-row-note">${harness.error}</p>`}
  </div>`;
}

export function HarnessModels() {
  const [data, setData] = useState(null);
  const [err, setErr] = useState('');
  const [busyId, setBusyId] = useState('');

  const load = signal => get('/api/models/harnesses', { signal, retryAuth: false })
    .then(r => {
      if (signal?.aborted) return;
      if (r?.ok === false) { setErr(r.error || t('models.harnesses.unavailable')); return; }
      setData(r);
      setErr('');
    })
    .catch(e => {
      if (!signal?.aborted) setErr(e?.message || t('models.harnesses.unavailable'));
    });

  useEffect(() => {
    const controller = new AbortController();
    load(controller.signal);
    const off = onChanged(event => {
      if (/^\/api\/(models|preset|engine|network|apikey)\b/.test(event.detail?.url || '')) load(controller.signal);
    });
    return () => { controller.abort(); off(); };
  }, []);

  const run = async (id, fn) => {
    setBusyId(id);
    try {
      const r = await fn();
      if (r?.ok === false) {
        toast(r.error || t('models.harnesses.unavailable'), 'err');
        return;
      }
      if (r?.harnesses) {
        setData(r);
        setErr('');
      }
    } catch (e) {
      toast(e?.message || t('models.harnesses.unavailable'), 'err');
    } finally {
      setBusyId('');
    }
  };

  const onToggle = (harness, on) => run(harness.id, async () => {
    if (!on) {
      const r = await post('/api/models/harnesses/remove', { id: harness.id });
      if (r?.ok !== false) toast(t('models.harnesses.removed', { name: harness.label }));
      return r;
    }
    const r = await post('/api/models/harnesses/apply', { id: harness.id, all: true, auto_sync: !!harness.auto_sync });
    if (r?.ok !== false) toast(t('models.harnesses.updated', { name: harness.label }));
    return r;
  });

  const onToggleModel = (harness, modelId, checked) => {
    const available = (data?.models || []).map(m => m.id);
    const next = new Set(harness.models || []);
    if (checked) next.add(modelId);
    else next.delete(modelId);
    const selected = available.filter(id => next.has(id));
    if (selected.length === 0) {
      return onToggle(harness, false);
    }
    const all = selected.length === available.length;
    return run(harness.id, () => post('/api/models/harnesses/apply', {
      id: harness.id,
      all,
      models: selected,
      auto_sync: !!harness.auto_sync,
    }));
  };

  const onToggleAutoSync = (harness, autoSync) => {
    const available = (data?.models || []).map(m => m.id);
    const selected = (harness.models || []).filter(id => available.includes(id));
    const all = !!harness.all_models || (available.length > 0 && selected.length === available.length);
    return run(harness.id, () => post('/api/models/harnesses/apply', {
      id: harness.id,
      all,
      models: all ? undefined : selected,
      auto_sync: autoSync,
    }));
  };

  const onRefresh = harness => run(harness.id, async () => {
    const r = await post('/api/models/harnesses/sync', { id: harness.id });
    if (r?.ok !== false) toast(t('models.harnesses.updated', { name: harness.label }));
    return r;
  });

  const available = Array.isArray(data?.models) ? data.models : [];
  const harnesses = Array.isArray(data?.harnesses) ? data.harnesses : [];

  return html`<section class="models-group hm-section" aria-labelledby="hm-heading">
    <div class="models-section-head">
      <h2 id="hm-heading">${t('models.harnesses.title')}</h2>
      <small>${t('models.harnesses.lead')}</small>
    </div>
    ${err && !data && html`<div class="models-card"><div class="models-row"><p class="hm-note">${err}</p></div></div>`}
    ${!data && !err && html`<div class="skeleton models-loading"></div>`}
    ${data && html`<div class="models-card hm-list">
      ${harnesses.map(h => html`<${HarnessRow}
        key=${h.id}
        harness=${h}
        available=${available}
        busy=${busyId === h.id}
        onToggle=${onToggle}
        onToggleModel=${onToggleModel}
        onToggleAutoSync=${onToggleAutoSync}
        onRefresh=${onRefresh} />`)}
    </div>`}
    ${data && available.length === 0 && html`<p class="hm-note">${t('models.harnesses.no_models')}</p>`}
  </section>`;
}
