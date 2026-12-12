// IA locale (Observateur multi-machines via Loom Nodes) : Unsloth Studio,
// moteurs locaux détectés, GPU en lecture seule et inventaire des modèles sur disque.
import { html, useState, useEffect, fmtBytes, cls } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { get, post } from '../../core/api.js';
import { Icon } from '../../ui/icons.js';
import { Modal, toast } from '../../ui/dialog.js';
import { usePhone } from '../../core/viewport.js';
import { PhoneHeader } from '../../app/phone-nav.js';
import { openTerminalWith } from '../terminals/page.js';

function ConfigModal({ config, machines, onClose, onSaved }) {
  const [dirs, setDirs] = useState((config?.model_dirs || []).join('\n'));
  const [urls, setUrls] = useState({ ...(config?.unsloth_url || {}) });
  const [busy, setBusy] = useState(false);

  const save = async () => {
    setBusy(true);
    const model_dirs = dirs.split('\n').map(s => s.trim()).filter(Boolean);
    const r = await post('/api/local-ai/config', { model_dirs, unsloth_url: urls }).catch(e => ({ ok: false, error: e.message }));
    setBusy(false);
    if (!r.ok) return toast(r.error || t('v2.local.config_err'), 'err');
    toast(t('v2.local.config_saved'));
    onSaved();
    onClose();
  };

  return html`<${Modal} title=${t('v2.local.config_title')} sub=${t('v2.local.config_sub')} onClose=${onClose}
      foot=${html`<button type="button" class="btn" onClick=${onClose}>${t('v2.common.cancel')}</button>
        <button type="button" class="btn primary" disabled=${busy} onClick=${save}>${t('v2.common.save')}</button>`}>
    <label class="field">
      <span>${t('v2.local.extra_dirs')}</span>
      <textarea class="textarea mono" rows="3" value=${dirs} placeholder="/home/lucas/IA/models" onInput=${e => setDirs(e.target.value)}></textarea>
    </label>
    ${(machines || []).map(m => html`<label class="field" key=${m.machine_id}>
      <span>${t('v2.local.unsloth_url', { name: m.machine_name || m.hostname })}</span>
      <input class="input mono" placeholder="https://lucas-tour-1.tailc9a458.ts.net/" value=${urls[m.machine_id] || ''}
        onInput=${e => setUrls({ ...urls, [m.machine_id]: e.target.value })} />
    </label>`)}
  </${Modal}>`;
}

function MachineLocalAICard({ m }) {
  const u = m.unsloth;
  const gpus = m.gpus || [];
  const models = m.models || [];
  const engines = m.engines || [];
  const hasAnything = (u && u.installed) || engines.length > 0 || models.length > 0 || gpus.length > 0;

  return html`<section class="card pad" style="margin-bottom:14px">
    <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;margin-bottom:10px">
      <i class=${cls('dot', m.online ? 'green' : 'red')}></i>
      <h2 style="margin:0;font-size:15px">${m.machine_name || m.hostname}</h2>
      <span class="muted mono" style="font-size:12px">${m.hostname}</span>
      <span class="grow"></span>
      ${u?.url && html`<a class="btn sm primary" href=${u.url} target="_blank" rel="noopener noreferrer"><${Icon} n="globe" />${t('v2.local.open_unsloth')}</a>`}
      ${m.online && html`<button type="button" class="btn sm" onClick=${() => openTerminalWith({ target: m.machine_id, title: 'Terminal · ' + (m.machine_name || m.hostname) })}><${Icon} n="terminal" />${t('v2.common.terminal')}</button>`}
    </div>

    ${m.error && html`<p class="muted" style="margin:0 0 8px">${t('v2.common.node_offline', { error: m.error })}</p>`}

    ${u && u.installed && html`<div class="set-line" style="padding:8px 0;border-top:1px solid var(--border)">
      <div class="set-l">
        <b>Unsloth Studio</b>
        <span class=${cls('tag', u.running ? 'green' : '')}>${u.running ? t('v2.common.online') : t('v2.common.stopped')}</span>
        ${u.version && html`<span class="mono muted">v${u.version}</span>`}
        ${u.up_to_date === true && html`<span class="tag green">${t('v2.common.up_to_date')}</span>`}
        ${u.up_to_date === false && html`<span class="tag amber">${t('v2.common.update_avail', { version: u.latest })}</span>`}
      </div>
      <div class="set-c">
        ${u.path && html`<span class="mono muted" style="font-size:12px">${u.path}</span>`}
      </div>
    </div>`}

    ${gpus.length > 0 && html`<div style="display:flex;gap:8px;flex-wrap:wrap;margin:8px 0">
      ${gpus.map((g, i) => html`<span key=${i} class="tag blue mono">
        ${g.name || 'GPU'} · ${Math.round((g.used || 0) / 1024 * 10) / 10} / ${Math.round((g.total || 0) / 1024 * 10) / 10} GB VRAM${g.util != null ? ` (${g.util}%)` : ''}
      </span>`)}
    </div>`}

    ${engines.length > 0 && html`<div style="margin-top:10px">
      <div class="muted" style="font-size:12px;margin-bottom:6px">${t('v2.local.engines')}</div>
      <div class="chips">${engines.map(e => html`<span key=${e.id} class="tag" title=${e.path || ''}>
        ${e.name}${e.version ? ' · ' + e.version : ''}
      </span>`)}</div>
    </div>`}

    ${models.length > 0 && html`<div style="margin-top:12px">
      <div class="muted" style="font-size:12px;margin-bottom:6px">${t('v2.local.models_count', { n: models.length })}</div>
      <div style="display:flex;flex-direction:column;gap:4px">
        ${models.map(mod => html`<div key=${mod.path} class="set-line" style="padding:6px 0;border-top:1px solid var(--border)">
          <div class="set-l" style="min-width:0">
            <span class="mono trunc" title=${mod.path}>${mod.name}</span>
            ${mod.quant && html`<span class="tag">${mod.quant}</span>`}
            <span class="tag">${mod.format}${mod.shards > 1 ? ` · ${mod.shards} shards` : ''}</span>
          </div>
          <div class="set-c"><span class="mono muted">${fmtBytes(mod.size)}</span></div>
        </div>`)}
      </div>
    </div>`}

    ${!hasAnything && !m.error && html`<p class="muted" style="margin:6px 0 0;font-size:13px">${t('v2.local.none')}</p>`}
  </section>`;
}

export function LocalPage() {
  const phone = usePhone();
  const [data, setData] = useState(null);
  const [busy, setBusy] = useState(false);
  const [cfgOpen, setCfgOpen] = useState(false);

  const load = async () => {
    setBusy(true);
    try {
      const r = await get('/api/local-ai', { timeout: 12000 });
      if (r.ok) setData(r);
    } catch (e) {
      toast(e.message || t('v2.local.probe_err'), 'err');
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => { load(); }, []);

  const machines = (data?.machines || []).slice().sort((a, b) => {
    const score = m => (m.unsloth?.installed ? 4 : 0) + ((m.models?.length || 0) > 0 ? 2 : 0) + ((m.gpus?.length || 0) > 0 ? 1 : 0);
    return score(b) - score(a);
  });

  const actions = phone ? html`
    <button type="button" class="icon-btn" aria-label=${t('v2.common.configure')} title=${t('v2.common.configure')} onClick=${() => setCfgOpen(true)}><${Icon} n="gear" /></button>
    <button type="button" class="icon-btn" disabled=${busy} aria-label=${t('v2.common.refresh')} title=${t('v2.common.refresh')} onClick=${load}><${Icon} n="refresh" /></button>
  ` : html`
    <button type="button" class="btn sm" onClick=${() => setCfgOpen(true)}><${Icon} n="gear" />${t('v2.common.configure')}</button>
    <button type="button" class="btn sm" disabled=${busy} onClick=${load}><${Icon} n="refresh" />${busy ? t('v2.common.probing') : t('v2.common.refresh')}</button>
  `;

  return html`<div class="view page">
    ${phone && html`<${PhoneHeader} title=${t('v2.local.title')} actions=${actions} />`}
    <div class="page-in">
      ${!phone && html`<div class="page-head">
        <div>
          <h1>${t('v2.local.title')}</h1>
          <p>${t('v2.local.lead')}</p>
        </div>
        <div class="chips">${actions}</div>
      </div>`}
      ${!data && html`<div class="skeleton" style="height:180px"></div>`}
      ${machines.map(m => html`<${MachineLocalAICard} key=${m.machine_id} m=${m} />`)}
      ${cfgOpen && html`<${ConfigModal} config=${data?.config} machines=${machines} onClose=${() => setCfgOpen(false)} onSaved=${load} />`}
    </div>
  </div>`;
}
