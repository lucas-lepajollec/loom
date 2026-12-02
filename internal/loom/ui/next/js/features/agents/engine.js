// Moteur d'agents de Loom : les CLI natifs tournent dans tmux sur la machine
// de Loom, sans serveur séparé. Ce panneau montre son état, la compatibilité
// des CLI installés avec la version vérifiée, l'import d'une installation
// Codeman et, pour une installation qui en dépend encore, le choix du serveur.
import { t } from '../../core/i18n.js';
import { html, useState, useEffect } from '../../core/lib.js';
import { confirm, toast } from '../../ui/dialog.js';
import { Group } from '../settings/kit.js';
import { gateway, api } from './client.js';
import { refreshConnection, refreshAll } from './store.js';
import { CliMark } from './new-session.js';

const STATE = { verified: 'agents.engine.cli_verified', newer: 'agents.engine.cli_newer', older: 'agents.engine.cli_older', missing: 'agents.engine.cli_missing', unverified: 'agents.engine.cli_unverified' };

export function EnginePanel() {
  const [info, setInfo] = useState(null);
  const [compat, setCompat] = useState(null);
  const [busy, setBusy] = useState('');
  const load = () => {
    gateway.backend().then(setInfo).catch(e => toast(e.message, 'err'));
    api.compatibility().then(setCompat).catch(() => setCompat(null));
  };
  useEffect(load, []);
  const native = info?.backend === 'loom';
  const importCodeman = async () => {
    if (!await confirm(t('agents.engine.import_title'), t('agents.engine.import_text'), { ok: t('agents.engine.import') })) return;
    setBusy('import');
    try {
      const r = await gateway.importCodeman();
      toast(t('agents.engine.imported', { n: r.import?.sessions || 0, live: r.import?.live || 0, cron: r.import?.cron || 0 }));
      await refreshAll();
    } catch (e) { toast(e.message, 'err'); } finally { setBusy(''); }
  };
  const switchTo = async (backend, withImport) => {
    const text = backend === 'loom' ? t('agents.engine.switch_loom_text') : t('agents.engine.switch_codeman_text');
    if (!await confirm(t('agents.engine.switch_title'), text, { ok: t('agents.engine.switch') })) return;
    setBusy(backend);
    try {
      await gateway.setBackend({ backend, import: !!withImport });
      await refreshConnection();
      await refreshAll().catch(() => {});
      load();
      toast(t('agents.engine.switched'));
    } catch (e) { toast(e.message, 'err'); } finally { setBusy(''); }
  };
  if (!info) return html`<div class="skeleton cm-admin-loading"></div>`;
  return html`
    <${Group} title=${t('agents.engine.title')}>
      <p class="cm-engine-lead">${native ? t('agents.engine.lead_loom') : t('agents.engine.lead_codeman')}</p>
      ${info.native_error && html`<p class="msg-err" role="alert">${info.native_error}</p>`}
      ${native && !info.native_available && html`<p class="note">${t('agents.engine.no_tmux')}</p>`}
    </${Group}>
    ${native && compat?.clis && html`<${Group} title=${t('agents.engine.compat')}>
      <p class="muted cm-engine-lead">${t('agents.engine.compat_lead')}</p>
      ${compat.clis.map(c => html`<div class="cm-engine-cli" key=${c.cli}>
        <${CliMark} mode=${c.cli} size="xs" />
        <span class="grow">${c.cli === 'claude' ? 'Claude Code' : c.cli === 'codex' ? 'Codex' : 'Antigravity'}</span>
        <span class="mono muted">${c.installed || '—'}</span>
        <span class="muted">${t(STATE[c.state] || STATE.unverified, { v: c.verified || '' })}</span>
      </div>`)}
    </${Group}>`}
    ${info.codeman_state && native && html`<${Group} title=${t('agents.engine.codeman')}>
      <p class="muted cm-engine-lead">${t('agents.engine.import_lead')}</p>
      <div class="cm-engine-acts"><button class="btn sm" disabled=${!!busy} onClick=${importCodeman}>${busy === 'import' && html`<span class="spinner"></span>`}${t('agents.engine.import')}</button></div>
    </${Group}>`}
    ${!native && html`<${Group} title=${t('agents.engine.move')}>
      <p class="muted cm-engine-lead">${t('agents.engine.move_lead')}</p>
      <div class="cm-engine-acts"><button class="btn sm primary" disabled=${!!busy || !info.native_available} onClick=${() => switchTo('loom', true)}>
        ${busy === 'loom' && html`<span class="spinner"></span>`}${t('agents.engine.move_action')}</button></div>
    </${Group}>`}
    ${native && info.codeman_configured && html`<${Group} title=${t('agents.engine.legacy')}>
      <p class="muted cm-engine-lead">${t('agents.engine.legacy_lead')}</p>
      <div class="cm-engine-acts"><button class="btn sm" disabled=${!!busy} onClick=${() => switchTo('codeman')}>${t('agents.engine.legacy_action')}</button></div>
    </${Group}>`}`;
}
