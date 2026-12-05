// Panneau du mode Bots : chaque bot comme un contact de messagerie (avatar,
// dernière activité), et sous le bot ouvert ses conversations, d'où qu'elles
// viennent (Loom, Matrix, tâche planifiée…).
import { html, useStore, useEffect, useState, cls } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { app } from '../../core/state.js';
import { Icon } from '../../ui/icons.js';
import { BotAvatar } from '../../ui/bot-avatar.js';
import { ago } from '../agents/rail.js';
import { bots, refreshBots, refreshSessions, watchBots, connectFound } from './store.js';
import { toast } from '../../ui/dialog.js';

// L'image du bot quand son moteur en a une (l'avatar d'un profil Hermes),
// sinon la marque tissée de Loom.
export function BotFace({ b, size, off }) {
  const [broken, setBroken] = useState('');
  if (b?.picture && broken !== b.picture) return html`<img class=${cls('bot-ava bot-pic', off && 'off')} src=${'/api/bots/' + encodeURIComponent(b.id) + '/picture?v=' + encodeURIComponent(b.picture)} width=${size} height=${size} alt="" loading="lazy" onError=${() => setBroken(b.picture)} />`;
  return html`<${BotAvatar} seed=${b?.avatar?.seed} glyph=${b?.avatar?.glyph} size=${size} class=${cls(off && 'off')} />`;
}

export const sourceLabel = s => ({ api_server: 'Loom', local: t('bots.src_local'), cron: t('bots.src_cron'), oneshot: t('bots.src_oneshot') }[s] || (s ? s.charAt(0).toUpperCase() + s.slice(1) : ''));
// « à l'instant », « il y a 4 min ».
export const since = ms => Date.now() - ms < 50000 ? t('bots.just_now') : t('bots.ago', { when: ago(ms) });
export const sessionTitle = s => s.title || (s.preview ? s.preview.slice(0, 60) : t('bots.untitled'));

function BotRow({ b, open, sessions }) {
  const last = sessions?.[0];
  const busy = b.status?.active_runs > 0;
  const line = !b.status?.online ? t('bots.offline') : last ? sessionTitle(last) : (b.role || t('bots.no_conversation'));
  return html`<a class=${cls('chat-link ses-row bot-row', busy && 'is-busy')} href=${'#/bots/' + encodeURIComponent(b.id)} aria-current=${open ? 'page' : undefined}>
    <${BotFace} b=${b} size=${30} off=${!b.status?.online} />
    <span class="bot-row-text">
      <span class="bot-row-top"><b>${b.name}</b>${busy ? html`<span class="loom-pulse ses-pulse" aria-hidden="true"><i></i><i></i><i></i><i></i></span>`
        : last && html`<small>${ago(last.last_active * 1000)}</small>`}</span>
      <span class="bot-row-last">${line}</span>
    </span>
  </a>`;
}

// Un bot trouvé sur une machine (un nouveau profil Hermes) : un clic le connecte.
export function FoundRow({ f }) {
  const [busy, setBusy] = useState(false);
  const kind = bots.get().kinds.find(k => k.id === f.kind)?.label?.split(' ')[0] || f.kind;
  const name = f.name || (f.profile === 'default' ? kind : f.profile.charAt(0).toUpperCase() + f.profile.slice(1));
  const connect = async () => {
    setBusy(true);
    const r = await connectFound(f);
    setBusy(false);
    if (!r?.ok) toast(r?.error || t('bots.save_failed'), 'err');
    else toast(t('bots.connected_toast', { name }));
  };
  return html`<div class="chat-link ses-row bot-row bot-found" title=${f.role || ''}>
    <${BotAvatar} seed=${[...f.profile].reduce((a, c) => a * 31 + c.charCodeAt(0), 7) % 99991 + 1} size=${30} class="off" />
    <span class="bot-row-text"><span class="bot-row-top"><b>${name}</b></span><span class="bot-row-last">${f.ready ? t('bots.found_on', { kind, machine: f.machine_name || f.machine }) : f.note === 'api_local' ? t('bots.api_local') : t('bots.api_off')}</span></span>
    <button type="button" class="btn sm" disabled=${busy || !f.ready} title=${f.ready ? '' : f.note === 'api_local' ? t('bots.api_local_hint') : t('bots.api_off_hint')} onClick=${connect}>${busy ? t('bots.checking') : t('bots.connect')}</button>
  </div>`;
}

export function BotsSide() {
  const { route } = useStore(app, s => ({ route: s.route }));
  const { list, loaded, sessions, found } = useStore(bots, s => ({ list: s.list, loaded: s.loaded, sessions: s.sessions, found: s.found }));
  useEffect(() => watchBots(), []);
  const openId = route.section === 'bots' ? route.sub : '';
  useEffect(() => { list.forEach(b => b.status?.online && refreshSessions(b.id)); }, [list.map(b => b.id + (b.status?.online ? 1 : 0)).join()]);
  const current = list.find(b => b.id === openId);
  const mine = current && (sessions[current.id] || []);
  return html`<div class="side-sec grow ses">
    <div class="side-list bot-side">
      ${list.map(b => html`<${BotRow} key=${b.id} b=${b} open=${b.id === openId && (!route.id || route.id.startsWith('@'))} sessions=${sessions[b.id]} />`)}
      ${found.map(f => html`<${FoundRow} key=${f.machine + f.profile} f=${f} />`)}
      ${loaded && !list.length && !found.length && html`<p class="ses-empty">${t('bots.side_empty')}</p>`}
      ${current && html`<div class="side-sec-h ses-h bot-sub"><span class="ses-label">${t('bots.conversations_of', { name: current.name })}</span><span class="grow"></span>
        <button class="icon-btn" aria-label=${t('bots.refresh')} title=${t('bots.refresh')} onClick=${() => { refreshBots(); refreshSessions(current.id); }}><${Icon} n="refresh" /></button></div>`}
      ${mine && mine.slice(0, 40).map(s => html`<a key=${s.id} class="chat-link ses-row" href=${'#/bots/' + encodeURIComponent(current.id) + '/' + encodeURIComponent(s.id)} aria-current=${route.id === s.id ? 'page' : undefined} title=${sourceLabel(s.source)}>
        <span class="ses-ico"><${Icon} n=${s.source === 'cron' ? 'history' : 'chat'} /></span>
        <span class="ses-title">${sessionTitle(s)}</span>
        <small class="ses-when">${ago(s.last_active * 1000)}</small>
      </a>`)}
    </div>
  </div>`;
}
