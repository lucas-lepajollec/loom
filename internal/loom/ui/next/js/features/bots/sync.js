// Synchro d'un bot. Le bot utilise les outils de Loom par la passerelle MCP,
// avec sa propre clé écrite dans ses réglages ; ce que la personne choisit en
// plus (second cerveau, skills, connexions) est copié sur sa machine, pour
// qu'il continue de travailler quand Loom ne répond plus. Sa mémoire et ses
// conversations restent à son moteur : rien à copier.
import { html, useState, useEffect, useStore } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { Icon } from '../../ui/icons.js';
import { Seg, Switch } from '../../ui/controls.js';
import { toast, confirm } from '../../ui/dialog.js';
import { since } from './side.js';
import { bots, loadSync, saveSync, linkLoom, runSync, mergeSync } from './store.js';

const LEVELS = ['full', 'ask', 'read', 'off'];
const AREAS = ['brain', 'memory', 'machines', 'connections', 'agents'];
const areaLabel = a => ({ brain: t('bots.area_brain'), memory: t('bots.area_memory'), machines: t('bots.area_machines'), connections: t('bots.area_connections'), agents: t('bots.area_agents') }[a]);
const levelLabel = l => ({ full: t('bots.level_full'), ask: t('bots.level_ask'), read: t('bots.level_read'), off: t('bots.level_off') }[l]);

function Section({ title, action, children }) {
  return html`<section class="bot-sec"><div class="bot-sec-h"><h3>${title}</h3><span class="grow"></span>${action}</div>${children}</section>`;
}

export function useBotSync(bot) {
  const s = useStore(bots, x => x.sync[bot.id]);
  useEffect(() => { loadSync(bot.id, true); }, [bot.id]);
  return s;
}

// Ce que le bot peut faire avec les outils de Loom, domaine par domaine.
export function LoomTools({ bot }) {
  const s = useBotSync(bot);
  const set = async (area, level) => {
    const r = await saveSync(bot.id, { access: { [area]: level } });
    if (!r?.ok) toast(r?.error || t('bots.save_failed'), 'err');
  };
  return html`<${Section} title=${t('bots.loom_tools')}>
    ${!s ? html`<div class="skeleton" style="height:16px;width:60%"></div>` : html`<div class="bot-list">
      ${AREAS.map(a => html`<label key=${a} class="bot-li bot-access"><span class="bot-li-t">${areaLabel(a)}</span>
        <select class="input sm" value=${s.access?.[a]} onChange=${e => set(a, e.target.value)} aria-label=${areaLabel(a)}>
          ${LEVELS.map(l => html`<option key=${l} value=${l}>${levelLabel(l)}</option>`)}</select></label>`)}
    </div>
    <p class="note">${s.link?.own ? t('bots.tools_own_key') : t('bots.tools_no_key')}</p>`}
  </${Section}>`;
}

// La passerelle de Loom dans les réglages MCP du bot, avec sa propre clé.
function Gateway({ bot, s }) {
  const [addr, setAddr] = useState('');
  const [busy, setBusy] = useState(false);
  useEffect(() => { if (!addr && s) setAddr(s.gateway_url || s.link?.url || s.suggest_url || ''); }, [s?.gateway_url, s?.link?.url]);
  const link = s?.link;
  const give = async () => {
    setBusy(true);
    const r = await linkLoom(bot.id, { url: addr.trim() });
    setBusy(false);
    if (!r?.ok) { toast(r?.error || t('bots.save_failed'), 'err'); return; }
    toast(t('bots.tools_given', { name: bot.name }));
    mergeSync(bot.id, { link: r.link, gateway_url: addr.trim() });
  };
  const take = async () => {
    if (!await confirm(t('bots.tools_remove_title', { name: bot.name }), t('bots.tools_remove_text'), { danger: true, ok: t('bots.tools_remove') })) return;
    setBusy(true);
    const r = await linkLoom(bot.id, { unlink: true });
    setBusy(false);
    if (!r?.ok) { toast(r?.error || t('bots.save_failed'), 'err'); return; }
    loadSync(bot.id, true);
  };
  return html`<${Section} title=${t('bots.gateway')}>
    ${!link ? html`<div class="skeleton" style="height:16px;width:70%"></div>` : html`
      <div class="bot-list">
        <div class="bot-li"><span class="bot-li-t">${t('bots.gateway_state')}</span>
          <small>${!link.url ? t('bots.gateway_none') : link.reachable ? t('bots.reachable') : t('bots.unreachable')}</small></div>
        ${link.url && html`<div class="bot-li"><span class="bot-li-t">${t('bots.gateway_key')}</span><small>${link.own ? t('bots.key_own') : t('bots.key_shared')}</small></div>`}
      </div>
      ${link.error && html`<p class="note warn">${link.error}</p>`}
      ${!link.own && html`<label class="field"><span>${t('bots.gateway_addr')}</span>
        <input class="input mono" value=${addr} placeholder="http://192.168.1.10:2510" onInput=${e => setAddr(e.target.value)} />
        <small>${t('bots.gateway_addr_hint')}</small></label>`}
      <div class="bot-row-actions">
        ${link.own ? html`<button class="btn sm" disabled=${busy} onClick=${take}>${t('bots.tools_remove')}</button>`
          : html`<button class="btn sm primary" disabled=${busy || !addr.trim()} onClick=${give}>${busy ? t('bots.checking') : link.url ? t('bots.tools_own') : t('bots.tools_give')}</button>`}
      </div>`}
  </${Section}>`;
}

function Connections({ bot, s }) {
  const [open, setOpen] = useState(false);
  const chosen = new Set(s.connections || []);
  const toggle = async c => {
    const next = new Set(chosen);
    if (next.has(c.name)) next.delete(c.name);
    else {
      if (c.secrets && !await confirm(t('bots.conn_copy_title', { name: c.name }), t('bots.conn_copy_text', { bot: bot.name }), { ok: t('bots.conn_copy') })) return;
      next.add(c.name);
    }
    const r = await saveSync(bot.id, { connections: [...next] });
    if (!r?.ok) toast(r?.error || t('bots.save_failed'), 'err');
  };
  const list = s.connections_available || [];
  return html`<div class="bot-li bot-sync-item">
    <span class="bot-li-t">${t('bots.sync_connections')}</span>
    <small>${chosen.size ? [...chosen].join(', ') : t('bots.sync_none')}</small>
    <button class="btn sm" aria-expanded=${String(open)} onClick=${() => setOpen(!open)}>${t('bots.choose')}</button>
  </div>
  ${open && html`<div class="bot-conn-pick">
    ${list.length ? list.map(c => html`<label key=${c.name} class="bot-li"><span class="bot-li-t">${c.name}</span>
      <small>${c.kind === 'http' ? t('bots.conn_http') : t('bots.conn_stdio')}${c.secrets ? ' · ' + t('bots.conn_secrets') : ''}</small>
      <${Switch} checked=${chosen.has(c.name)} label=${c.name} onChange=${() => toggle(c)} /></label>`)
      : html`<p class="note">${t('bots.conn_empty')}</p>`}
    <p class="note">${t('bots.conn_note')}</p>
  </div>`}`;
}

export function BotSync({ bot }) {
  const s = useBotSync(bot);
  const [busy, setBusy] = useState(false);
  if (!s) return html`<div class="bot-sheet"><div class="skeleton" style="height:72px"></div></div>`;
  if (!s.supported) return html`<div class="bot-sheet"><p class="note">${t('bots.sync_unsupported')}</p></div>`;
  const engine = (bots.get().kinds.find(k => k.id === bot.kind)?.label || bot.kind).split(' ')[0];
  const patch = async p => { const r = await saveSync(bot.id, p); if (!r?.ok) toast(r?.error || t('bots.save_failed'), 'err'); };
  const sync = async () => {
    setBusy(true);
    const r = await runSync(bot.id);
    setBusy(false);
    if (!r?.ok) { toast(r?.error || t('bots.save_failed'), 'err'); return; }
    mergeSync(bot.id, r.sync);
    toast(r.sync.last_error ? t('bots.sync_partial') : t('bots.sync_done'), r.sync.last_error ? 'err' : undefined);
  };
  const items = s.items || [];
  const pending = items.reduce((n, x) => n + (x.pending || 0), 0);
  const brainItems = items.filter(x => x.kind === 'brain');
  const skillItem = items.find(x => x.kind === 'skills');
  const copy = s.mode === 'copy';
  return html`<div class="bot-sheet bot-sync">
    <p class="note">${t('bots.sync_lead', { name: bot.name })}</p>
    <${Seg} value=${s.mode} label=${t('bots.sync_mode')} options=${[{ value: 'tools', label: t('bots.sync_tools_only') }, { value: 'copy', label: t('bots.sync_tools_copy') }]} onChange=${mode => patch({ mode })} />

    <${Gateway} bot=${bot} s=${s} />

    ${copy && html`<${Section} title=${t('bots.sync_items')}>
      <div class="bot-list">
        <label class="bot-li bot-sync-item"><span class="bot-li-t">${t('bots.area_brain')}</span>
          <small>${(s.sources || []).map(x => x.label + ' · ' + (x.git ? t('bots.copy_git') : t('bots.copy_files'))).join(', ') || t('bots.sync_none')}</small>
          <${Switch} checked=${s.brain} label=${t('bots.area_brain')} onChange=${v => patch({ brain: v })} /></label>
        <label class="bot-li bot-sync-item"><span class="bot-li-t">${t('bots.skills')}</span>
          <small>${t('bots.skills_copy', { n: s.skill_count, engine })}</small>
          <${Switch} checked=${s.skills} label=${t('bots.skills')} onChange=${v => patch({ skills: v })} /></label>
        <${Connections} bot=${bot} s=${s} />
        <div class="bot-li"><span class="bot-li-t">${t('bots.sync_memory')}</span><small>${t('bots.sync_in_engine', { engine })}</small></div>
      </div>
    </${Section}>`}

    <${Section} title=${t('bots.sync_state')}>
      <div class="bot-list">
        <div class="bot-li"><span class="bot-li-t">${t('bots.sync_last')}</span><small>${s.running ? t('bots.sync_running') : s.last_sync ? since(s.last_sync * 1000) : t('bots.sync_never')}</small></div>
        <div class="bot-li"><span class="bot-li-t">${t('bots.sync_pending')}</span><small>${pending ? t('bots.sync_pending_n', { n: pending }) : t('bots.sync_none')}</small></div>
        ${brainItems.map(x => html`<div key=${x.name} class="bot-li"><span class="bot-li-t">${x.name}</span>
          <small>${x.error ? t('bots.sync_failed') : (x.detail === 'git' ? t('bots.copy_git_done') : x.detail === 'kept' ? t('bots.copy_kept') : x.note ? t('bots.copy_fallback') : t('bots.copy_files_done'))}</small></div>`)}
        ${skillItem && html`<div class="bot-li"><span class="bot-li-t">${t('bots.skills')}</span><small>${skillItem.error ? t('bots.sync_failed') : t('bots.skills_copied', { n: skillItem.detail })}</small></div>`}
        ${items.filter(x => x.error && (x.kind === 'connection' || x.kind === 'guide')).map(x => html`<div key=${x.kind + x.name} class="bot-li"><span class="bot-li-t">${x.name}</span><small>${t('bots.sync_failed')}</small></div>`)}
      </div>
      ${brainItems.filter(x => x.note && !x.error).map(x => html`<p key=${x.name} class="note">${t('bots.copy_fallback_why', { why: x.note })}</p>`)}
      ${items.filter(x => x.error).map(x => html`<p key=${"e" + x.kind + x.name} class="note">${x.name} · ${x.error}</p>`)}
      <div class="bot-row-actions"><button class="btn sm primary" disabled=${busy || s.running} onClick=${sync}><${Icon} n="refresh" />${busy ? t('bots.sync_running') : t('bots.sync_now')}</button></div>
      ${copy && html`<p class="note">${t('bots.sync_auto')}</p>`}
    </${Section}>
  </div>`;
}
