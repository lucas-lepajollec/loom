// Gestion des connexions : logos, édition des skills et retour en arrière.
// Toute suppression ou modification garde l'état précédent une semaine
// (contrat serveur : connection_edits.go) ; l'interface demande confirmation
// avant d'écrire et propose « Annuler » juste après.
import { html, useState, useEffect, useRef, createStore, useStore } from '../../core/lib.js';
import { t, locale } from '../../core/i18n.js';
import { get, post } from '../../core/api.js';
import { Icon, LoomMark } from '../../ui/icons.js';
import { Modal, confirm, toast } from '../../ui/dialog.js';

const msg = (key, values) => t(`connections.manage.${key}`, values);

// ---- Logos ----

const logoStore = createStore({ logos: {}, loaded: false });
let logoLoading = null;
export function reloadLogos() {
  logoLoading = get('/api/connections/logo').then(r => { if (r?.ok) logoStore.set({ logos: r.logos || {}, loaded: true }); }).catch(() => {}).finally(() => { logoLoading = null; });
  return logoLoading;
}
export function useLogos() {
  const st = useStore(logoStore);
  useEffect(() => { if (!st.loaded && !logoLoading) reloadLogos(); }, []);
  return st.logos;
}
export const logoURL = (key, at) => '/api/connections/logo?key=' + encodeURIComponent(key) + '&v=' + at;

export function ConnTile({ logoKey, icon }) {
  const logos = useLogos();
  const at = logoKey && logos[logoKey];
  return html`<span class=${'cx-tile' + (at ? ' has-logo' : '')} aria-hidden="true">${at
    ? html`<img src=${logoURL(logoKey, at)} alt="" loading="lazy" decoding="async" />`
    : icon === 'loom' ? html`<${LoomMark} size=${22} />` : html`<${Icon} n=${icon} />`}</span>`;
}

const readAsDataURL = file => new Promise((resolve, reject) => {
  const r = new FileReader();
  r.onload = () => resolve(r.result);
  r.onerror = () => reject(r.error);
  r.readAsDataURL(file);
});

export function LogoField({ logoKey, name, compact = false }) {
  const logos = useLogos();
  const input = useRef();
  const [busy, setBusy] = useState(false);
  const has = !!logos[logoKey];
  const send = async file => {
    setBusy(true);
    try {
      const data = file ? await readAsDataURL(file) : '';
      const r = await post('/api/connections/logo', { key: logoKey, data });
      if (!r.ok) return toast(r.error || msg('logo_failed'), 'err');
      logoStore.set({ logos: r.logos || {}, loaded: true });
    } catch (e) { toast(e.message || msg('logo_failed'), 'err'); }
    finally { setBusy(false); }
  };
  const pick = async e => {
    const file = e.currentTarget.files?.[0];
    e.currentTarget.value = '';
    if (!file) return;
    if (file.size > 256 * 1024) return toast(msg('logo_too_big'), 'err');
    send(file);
  };
  const remove = async () => {
    if (await confirm(msg('logo_remove_title'), msg('logo_remove_text', { name }), { ok: msg('logo_remove'), danger: true })) send('');
  };
  return html`<div class=${compact ? 'cx-logo-compact' : 'cx-logo-field'}>
    ${!compact && html`<${ConnTile} logoKey=${logoKey} icon="upload" />`}
    <div class="cx-logo-acts">
      <button type="button" class=${compact ? 'btn' : 'btn sm'} title=${msg('logo_hint')} disabled=${busy} onClick=${() => input.current?.click()}>${has ? msg('logo_change') : msg('logo_add')}</button>
      ${has && html`<button type="button" class="btn sm" disabled=${busy} onClick=${remove}>${msg('logo_remove')}</button>`}
      <input ref=${input} type="file" accept="image/png,image/jpeg,image/webp,image/gif,image/svg+xml" hidden onChange=${pick} />
    </div>
    ${!compact && html`<small class="muted">${msg('logo_hint')}</small>`}
  </div>`;
}

// ---- Historique et annulation ----

export async function loadHistory() {
  const r = await get('/api/connections/history').catch(() => null);
  return r?.ok ? r.history || [] : [];
}

export async function restore(id) {
  const r = await post('/api/connections/history', { id }).catch(e => ({ ok: false, error: e.message }));
  if (!r.ok) toast(r.error || msg('restore_failed'), 'err');
  return r.ok;
}

// Juste après une suppression : propose de l'annuler depuis le toast.
export async function offerUndo(kind, name, text, onRestored) {
  const latest = (await loadHistory()).find(h => h.kind === kind && h.name === name);
  toast(text, '', latest && { label: msg('undo'), run: async () => { if (await restore(latest.id)) { toast(msg('restored', { name })); onRestored?.(); } } });
}

const when = ms => new Date(ms).toLocaleString(locale(), { weekday: 'short', hour: '2-digit', minute: '2-digit' });
const left = ms => {
  const h = Math.max(0, Math.round((ms - Date.now()) / 3600000));
  return h >= 24 ? msg('left_d', { d: Math.round(h / 24) }) : msg('left_h', { h });
};

export function RecentChanges({ version, onRestored }) {
  const [list, setList] = useState(null);
  const [busy, setBusy] = useState('');
  useEffect(() => { loadHistory().then(setList); }, [version]);
  if (!list?.length) return null;
  const back = async h => {
    const what = h.kind === 'mcp' ? 'MCP ' + h.name : h.name;
    if (!await confirm(msg('restore_title', { name: what }), msg(h.action === 'deleted' ? 'restore_deleted' : 'restore_changed', { name: what }), { ok: msg('restore') })) return;
    setBusy(h.id);
    const ok = await restore(h.id);
    setBusy('');
    if (ok) { toast(msg('restored', { name: what })); onRestored?.(); loadHistory().then(setList); }
  };
  return html`<details class="cx-group cx-history">
    <summary class="cx-group-h">${msg('history', { n: list.length })}</summary>
    <p class="cx-note">${msg('history_lead')}</p>
    <ul class="cx-rows cx-history-list">${list.map(h => html`<li key=${h.id} class="cx-history-row">
      <span class="cx-history-what"><b>${h.kind === 'mcp' ? 'MCP · ' + h.name : h.name}</b>
        <small class="muted">${msg(h.action === 'deleted' ? 'was_deleted' : 'was_changed')} · ${when(h.at)}${h.by === 'agent' ? ' · ' + msg('by_agent') : ''} · ${left(h.expires)}</small></span>
      <button type="button" class="btn sm" disabled=${!!busy} onClick=${() => back(h)}>${msg('restore')}</button>
    </li>`)}</ul>
  </details>`;
}

// ---- Skills ----

export function SkillEditor({ name, raw, onClose, onSaved }) {
  const [text, setText] = useState(raw);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const changed = text !== raw;
  const save = async () => {
    if (!await confirm(msg('save_title', { name }), msg('save_text'), { ok: msg('save') })) return;
    setBusy(true); setError('');
    const r = await post('/api/capabilities/skill/edit', { action: 'save', name, raw: text, expect: raw }).catch(e => ({ ok: false, error: e.message }));
    setBusy(false);
    if (!r.ok) return setError(r.error || msg('save_failed'));
    toast(msg('saved', { name }));
    onSaved(r);
  };
  return html`<${Modal} title=${msg('edit_title', { name })} sub=${msg('edit_sub')} class="cx-skill-editor" onClose=${busy ? undefined : onClose}
      foot=${html`<button class="btn" disabled=${busy} onClick=${onClose}>${t('ui.dialog.annuler')}</button>
        <button class="btn primary" disabled=${busy || !changed} onClick=${save}>${msg('save')}</button>`}>
    <textarea class="input mono cx-skill-text" aria-label="SKILL.md" spellcheck="false" value=${text} onInput=${e => setText(e.currentTarget.value)}></textarea>
    ${error && html`<p role="alert" class="cx-note msg-err">${error}</p>`}
  </${Modal}>`;
}

export function NewSkillDialog({ onClose, onCreated }) {
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [body, setBody] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const slug = name.trim().toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 64);
  const create = async () => {
    setBusy(true); setError('');
    const r = await post('/api/capabilities/skill/edit', { action: 'create', name: slug, description, body }).catch(e => ({ ok: false, error: e.message }));
    setBusy(false);
    if (!r.ok) return setError(r.error || msg('save_failed'));
    toast(msg('created', { name: slug }));
    onCreated(r);
  };
  return html`<${Modal} title=${msg('new_title')} sub=${msg('new_sub')} class="cx-skill-editor" onClose=${busy ? undefined : onClose}
      foot=${html`<button class="btn" disabled=${busy} onClick=${onClose}>${t('ui.dialog.annuler')}</button>
        <button class="btn primary" disabled=${busy || !slug || !description.trim() || !body.trim()} onClick=${create}>${msg('create')}</button>`}>
    <div class="sb-form">
      <label class="field"><span>${msg('name')}</span><input class="input mono" value=${name} placeholder="deploy-site" onInput=${e => setName(e.currentTarget.value)} />
        ${slug && slug !== name.trim() && html`<small class="muted">${msg('name_as', { slug })}</small>`}</label>
      <label class="field"><span>${msg('description')}</span><input class="input" value=${description} placeholder=${msg('description_ph')} onInput=${e => setDescription(e.currentTarget.value)} /></label>
      <label class="field"><span>${msg('instructions')}</span><textarea class="input mono cx-skill-text short" spellcheck="false" value=${body} placeholder=${msg('instructions_ph')} onInput=${e => setBody(e.currentTarget.value)}></textarea></label>
      ${error && html`<p role="alert" class="cx-note msg-err">${error}</p>`}
    </div>
  </${Modal}>`;
}

export async function deleteSkill(name, { onDeleted, reload }) {
  if (!await confirm(msg('delete_title', { name }), msg('delete_text', { name }), { ok: msg('delete'), danger: true })) return false;
  const r = await post('/api/capabilities/skill/edit', { action: 'delete', name }).catch(e => ({ ok: false, error: e.message }));
  if (!r.ok) { toast(r.error || msg('delete_failed'), 'err'); return false; }
  onDeleted?.(r);
  offerUndo('skill', name, msg('deleted', { name }), reload);
  return true;
}
