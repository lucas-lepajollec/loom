// Ajouter ou modifier un bot : son moteur, sa machine, l'adresse de son API
// et sa clé (gardée par le serveur Loom), puis son nom, son rôle et son
// avatar. Loom vérifie que le bot répond avant de l'enregistrer.
import { html, useState, useEffect } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { get, post } from '../../core/api.js';
import { Modal, toast } from '../../ui/dialog.js';
import { Seg } from '../../ui/controls.js';
import { Icon } from '../../ui/icons.js';
import { BotAvatar, newSeed } from '../../ui/bot-avatar.js';
import { bots, saveBot, refreshBots, refreshFound } from './store.js';
import { BotFace } from './side.js';

// Choisir l'avatar : la graine, ou une lettre posée dessus.
export function AvatarPicker({ value, name, onChange }) {
  const [options, setOptions] = useState(() => [value.seed, ...Array.from({ length: 7 }, newSeed)]);
  return html`<div class="bot-ava-pick">
    <div class="bot-ava-grid" role="radiogroup" aria-label=${t('bots.avatar')}>
      ${options.map(seed => html`<button type="button" key=${seed} role="radio" aria-checked=${String(seed === value.seed)} class="bot-ava-opt" onClick=${() => onChange({ ...value, seed })}>
        <${BotAvatar} seed=${seed} glyph=${value.glyph} size=${40} /></button>`)}
      <button type="button" class="icon-btn" aria-label=${t('bots.avatar_more')} title=${t('bots.avatar_more')} onClick=${() => setOptions([value.seed, ...Array.from({ length: 7 }, newSeed)])}><${Icon} n="refresh" /></button>
    </div>
    <label class="field bot-glyph"><span>${t('bots.avatar_glyph')}</span>
      <input class="input" maxlength="2" value=${value.glyph || ''} placeholder=${(name || 'B').trim().charAt(0).toUpperCase()} onInput=${e => onChange({ ...value, glyph: e.target.value.trim().slice(0, 2) })} /></label>
  </div>`;
}

export function BotDialog({ bot, onClose }) {
  const kinds = bots.get().kinds;
  const [machines, setMachines] = useState([]);
  const [v, setV] = useState(() => bot ? { ...bot, key: '' } : { kind: kinds[0]?.id || 'hermes', name: '', machine: '', url: '', key: '', role: '', profile: '', avatar: { seed: newSeed(), glyph: '' } });
  const [busy, setBusy] = useState(false);
  // Un bot Loom est un bot de son moteur : « Créer » le fait créer par une
  // installation déjà connectée (un profil Hermes), « Connecter » rejoint un
  // bot qui existe déjà.
  const installs = bots.get().installs.filter(i => i.ready && kinds.find(k => k.id === i.kind)?.can_create);
  const [mode, setMode] = useState(installs.length ? 'create' : 'connect');
  const [via, setVia] = useState(installs[0] ? installs[0].kind + '|' + installs[0].machine : '');
  const creating = !bot && mode === 'create';
  const set = patch => setV(x => ({ ...x, ...patch }));
  const kind = kinds.find(k => k.id === v.kind) || kinds[0] || { default_port: 8642 };
  useEffect(() => { get('/api/machines').then(r => setMachines((r?.machines || []).filter(m => m.host))).catch(() => {}); }, []);
  const pickMachine = id => {
    const m = machines.find(x => x.id === id);
    const auto = !v.url || machines.some(x => v.url === 'http://' + x.host + ':' + kind.default_port);
    set({ machine: id, ...(m && auto ? { url: 'http://' + m.host + ':' + kind.default_port } : {}) });
  };
  const save = async () => {
    setBusy(true);
    const r = creating ? await post('/api/bots/create', { kind: via.split('|')[0], machine: via.split('|')[1], name: v.name, role: v.role, avatar: v.avatar }, { timeout: 120000 }) : await saveBot({ ...v, id: bot?.id || '' });
    setBusy(false);
    if (!r?.ok) { toast(r?.error || t('bots.save_failed'), 'err'); return; }
    await refreshBots(); refreshFound(true);
    onClose(r.bot);
  };
  const ready = v.name.trim() && (bot || (creating ? via : v.url.trim() && v.key.trim()));
  return html`<${Modal} wide title=${bot ? t('bots.edit_title', { name: bot.name }) : t('bots.add_title')} sub=${bot ? '' : creating ? t('bots.create_sub') : t('bots.add_sub')} onClose=${() => onClose()}
    foot=${html`<button class="btn" onClick=${() => onClose()}>${t('machines.edit.annuler')}</button>
      <button class="btn primary" disabled=${busy || !ready} onClick=${save}>${busy ? (creating ? t('bots.creating') : t('bots.checking')) : bot ? t('bots.save') : creating ? t('bots.create') : t('bots.connect')}</button>`}>
    <div class="bot-form">
      ${!bot && installs.length > 0 && html`<${Seg} value=${mode} label=${t('bots.add_title')} options=${[{ value: 'create', label: t('bots.mode_create') }, { value: 'connect', label: t('bots.mode_connect') }]} onChange=${setMode} />`}
      <div class="bot-form-id">
        ${bot?.picture ? html`<${BotFace} b=${bot} size=${64} />` : html`<${BotAvatar} seed=${v.avatar.seed} glyph=${v.avatar.glyph} size=${64} />`}
        <div class="bot-form-fields">
          <label class="field"><span>${t('bots.name')}</span><input class="input" value=${v.name} placeholder=${creating ? t("bots.name_ph_new") : "Hermes"} onInput=${e => set({ name: e.target.value })} /></label>
          ${creating ? html`<label class="field"><span>${t('bots.soul')}</span><textarea class="input" rows="4" value=${v.role} placeholder=${t('bots.soul_ph')} onInput=${e => set({ role: e.target.value })}></textarea><small>${t('bots.soul_hint')}</small></label>`
            : html`<label class="field"><span>${t('bots.role')}</span><input class="input" value=${v.role} placeholder=${t('bots.role_ph')} onInput=${e => set({ role: e.target.value })} /></label>`}
          ${bot?.profile && bot?.machine && html`<small class="note">${t('bots.identity_in_engine', { engine: (kind.label || v.kind).split(' ')[0] })}</small>`}
        </div>
      </div>
      ${!bot?.picture && html`<${AvatarPicker} value=${v.avatar} name=${v.name} onChange=${avatar => set({ avatar })} />`}
      ${creating && installs.length > 1 && html`<label class="field"><span>${t('bots.create_in')}</span><select class="input" value=${via} onChange=${e => setVia(e.target.value)}>
        ${installs.map(i => html`<option value=${i.kind + '|' + i.machine}>${(kinds.find(k => k.id === i.kind)?.label || i.kind) + ' · ' + (i.machine_name || i.machine)}</option>`)}</select></label>`}
      ${!creating && html`<div class="bot-connect-fields">
      ${!bot && kinds.length > 1 && html`<div class="field"><span>${t('bots.kind')}</span><${Seg} value=${v.kind} label=${t('bots.kind')} options=${kinds.map(k => ({ value: k.id, label: k.label }))} onChange=${kind => set({ kind })} /></div>`}
      <label class="field"><span>${t('bots.machine')}</span>
        <select class="input" value=${v.machine} onChange=${e => pickMachine(e.target.value)}>
          <option value="">${t('bots.machine_none')}</option>
          ${machines.map(m => html`<option value=${m.id}>${m.name} · ${m.host}</option>`)}
        </select>
        <small>${t('bots.machine_hint')}</small></label>
      <label class="field"><span>${t('bots.url')}</span><input class="input mono" value=${v.url} placeholder=${'http://192.168.1.20:' + kind.default_port} onInput=${e => set({ url: e.target.value })} /></label>
      <label class="field"><span>${t('bots.key')}</span><input class="input mono" type="password" autocomplete="off" value=${v.key} placeholder=${bot ? t('bots.key_keep') : ''} onInput=${e => set({ key: e.target.value })} />
        <small>${t('bots.key_hint')}</small></label>
      <details class="bot-more"><summary>${t('bots.advanced')}</summary>
        <label class="field"><span>${t('bots.profile')}</span><input class="input mono" value=${v.profile} placeholder="default" onInput=${e => set({ profile: e.target.value })} />
          <small>${t('bots.profile_hint')}</small></label>
      </details>
      </div>`}
    </div>
  </${Modal}>`;
}
