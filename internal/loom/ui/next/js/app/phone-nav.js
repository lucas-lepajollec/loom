import { html, useStore, useEffect, useState, useRef, cls, baseName, createStore } from '../core/lib.js';
import { t } from '../core/i18n.js';
import { app, engineState, phoneBack, phoneTab, go } from '../core/state.js';
import { agents, attentionOf, sessionList } from '../features/agents/store.js';
import { openSession } from '../features/agents/nav.js';
import { CliMark } from '../features/agents/new-session.js';
import { openPalette } from './palette.js';
import { Icon, LoomMark } from '../ui/icons.js';
import { Portal } from '../ui/dialog.js';
import { engineKind } from '../features/local/page.js';

export const phoneDrawer = createStore({ open: false });
export const openPhoneDrawer = () => phoneDrawer.set({ open: true });
export const closePhoneDrawer = () => phoneDrawer.set({ open: false });

// En-tête commun des pages du téléphone : boutons ronds flottants en haut
// (menu à gauche, actions groupées en capsule à droite), grand titre dessous.
// Le grand titre se replie dans la barre dès que la page défile.
export function PhoneHeader({ title, actions, lead, children }) {
  const [small, setSmall] = useState(false);
  const head = useRef();
  useEffect(() => {
    if (!title) return;
    const page = head.current?.parentElement;
    const onScroll = e => {
      const el = e.target;
      if (!(el instanceof Element) || !page?.contains(el) || el.closest('.dialog, .phone-title')) return;
      setSmall(was => el.scrollTop > (was ? 8 : 28));
    };
    document.addEventListener('scroll', onScroll, true);
    return () => document.removeEventListener('scroll', onScroll, true);
  }, [title]);
  return html`<header class=${cls('phone-title', small && 'is-small')} ref=${head}>
    <div class="phone-bar">${lead || html`<${BurgerButton} />`}<span class="grow"></span><span class="phone-bar-title" aria-hidden="true">${title}</span>${actions && html`<div class="phone-capsule">${actions}</div>`}</div>
    ${title && html`<div class="phone-big"><h1>${title}</h1></div>`}${children}
  </header>`;
}

export function BackButton() {
  return html`<button type="button" class="icon-btn phone-back" aria-label=${t('mobile.back')} onClick=${phoneBack}><${Icon} n="left" /></button>`;
}

export function BurgerButton() {
  return html`<button type="button" class="icon-btn phone-burger" aria-label=${t('app.shell.navigation')} aria-haspopup="dialog" onClick=${openPhoneDrawer}><${Icon} n="menu" /></button>`;
}

export function PhoneBackLink({ parent }) {
  const label = parent === 'machines' ? t('settings.machines.machines')
    : parent === 'settings' ? t('settings.page.reglages') : t('mobile.back');
  return html`<a class="icon-btn phone-back phone-back-link" href=${'#/' + parent} aria-label=${label}><${Icon} n="left" /></a>`;
}

export function PhoneTabs({ route, count, updates = 0 }) {
  const active = phoneTab(route);
  if (!active) return null;
  const tabs = [
    ['sessions', 'sessions', 'chat', t('mobile.sessions')],
    ['inbox', 'inbox', 'inbox', t('mobile.inbox')],
    ['files', 'files', 'folder', t('files.title')],
    ['machines', 'machines', 'server', t('settings.machines.machines')],
  ];
  const index = tabs.findIndex(([id]) => id === active);
  return html`<nav class="phone-tabs" aria-label=${t('app.shell.navigation')} style=${'--tab:' + index}>
    <span class="phone-tab-ind" aria-hidden="true"></span>
    ${tabs.map(([id, href, icon, label]) => html`<a key=${id} href=${'#/' + href} aria-current=${id === active ? 'page' : undefined}>
      <${Icon} n=${icon} /><span>${label}</span>
      ${id === 'inbox' && count > 0 && html`<span class="phone-badge" aria-label=${t('mobile.attention_count', { n: count })}>${count}</span>`}
      ${id === 'inbox' && !count && updates > 0 && html`<span class="phone-update-dot" aria-label=${t('notif.update_available')}></span>`}
    </a>`)}
  </nav>`;
}

function recentSessions(nav) {
  const chats = (nav?.conversations || []).map(c => ({ kind: 'chat', id: c.id, title: c.title || t('app.shell.nouvelle_discussion'), at: c.updated_at || c.saved_at || 0, working: c.status === 'running' }));
  const live = sessionList().map(s => ({ kind: 'agent', id: s.id, mode: s.mode, title: s.name || s.id.slice(0, 8), at: s.lastActivityAt || s.createdAt || 0, working: ['working', 'starting'].includes(attentionOf(s)) }));
  return [...chats, ...live].sort((a, b) => new Date(b.at || 0) - new Date(a.at || 0)).slice(0, 4);
}

// Menu latéral : l'écran courant glisse à droite et s'arrondit, le menu
// apparaît dessous. Il reste monté le temps de l'animation de fermeture.
export function PhoneDrawerMenu({ route, count }) {
  const open = useStore(phoneDrawer, s => s.open);
  const [shown, setShown] = useState(open);
  const { status, unavailable, engineNode, serverInfo, nav } = useStore(app, s => ({
    status: s.status, unavailable: s.unavailable.status, engineNode: s.engineNode, serverInfo: s.serverInfo, nav: s.nav,
  }));
  useStore(agents, st => st.order);
  useEffect(() => { if (open) closePhoneDrawer(); }, [route.section, route.sub, route.id]);
  useEffect(() => {
    const root = document.documentElement;
    if (open) {
      setShown(true);
      const frame = requestAnimationFrame(() => root.classList.add('phone-drawer-open'));
      return () => { cancelAnimationFrame(frame); root.classList.remove('phone-drawer-open'); };
    }
    root.classList.remove('phone-drawer-open');
    const timer = setTimeout(() => setShown(false), 400);
    return () => clearTimeout(timer);
  }, [open]);
  useEffect(() => {
    if (!open) return;
    const root = document.getElementById('app');
    if (root && 'inert' in root) root.inert = true;
    const onKey = e => { if (e.key === 'Escape') { e.preventDefault(); closePhoneDrawer(); } };
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('keydown', onKey);
      if (root && 'inert' in root && !document.querySelector('.dialog[aria-modal="true"]')) root.inert = false;
    };
  }, [open]);
  if (!shown) return null;

  const st = engineState(status);
  const running = !!status?.active;
  const tone = unavailable ? 'amber' : st.tone;
  const engLabel = unavailable ? t('models.engine.unavailable') : running && status?.health ? t('local.page.pret')
    : running && !status?.load_error ? t('models.engine.starting') : st.label;
  const engSub = [engineKind(engineNode?.kind || status?.engine_kind), engineNode?.hostname || serverInfo?.hostname, status?.health && !unavailable && (status?.model_name || baseName(status?.model))].filter(Boolean).join(' · ');

  const sec = route.section;
  const primary = [
    ['sessions', 'chat', t('mobile.sessions'), sec === 'sessions', 0],
    ['inbox', 'inbox', t('mobile.inbox'), sec === 'inbox', count],
    ['files', 'folder', t('files.title'), sec === 'files', 0],
    ['machines', 'server', t('settings.machines.machines'), sec === 'machines' || sec === 'terminals', 0],
  ];
  const space = [
    ['cloud', 'chip', t('models.title'), ['cloud', 'local', 'voice', 'jarvis', 'harnesses'].includes(sec)],
    ['agents', 'agent', t('agents.title'), sec === 'agents'],
    ['connections', 'plug', t('agents.links.title'), sec === 'connections'],
    ['tools', 'tool', t('tools.title'), sec === 'tools'],
    ['quotas', 'chart', t('app.groups.activity'), ['quotas', 'usage', 'market'].includes(sec)],
    ['more/jarvis', 'waveform', t('mobile.talk_jarvis'), sec === 'more' && route.sub === 'jarvis'],
  ];
  const recents = recentSessions(nav);
  const item = ([href, icon, label, active, badge]) => html`<a key=${href} class="phone-drawer-item" href=${'#/' + href} aria-current=${active ? 'page' : undefined} onClick=${closePhoneDrawer}>
    <${Icon} n=${icon} /><span>${label}</span>${badge > 0 && html`<em class="phone-drawer-badge">${badge}</em>`}</a>`;

  return html`<${Portal}><div class="phone-drawer-scrim">
    <aside class="phone-drawer" role="dialog" aria-modal="true" aria-label=${t('app.shell.navigation')}>
      <header class="phone-drawer-head">
        <span class="phone-drawer-brand"><${LoomMark} size=${24} /><b>Loom</b></span>
        <span class="grow"></span>
        <button type="button" class="icon-btn phone-drawer-search" aria-label=${t('app.palette.rechercher')} onClick=${() => { closePhoneDrawer(); openPalette(); }}><${Icon} n="search" /></button>
      </header>
      <nav class="phone-drawer-body" aria-label=${t('app.shell.navigation')}>
        ${recents.length > 0 && html`<h2>${t('mobile.recent')}</h2>
          <div class="phone-drawer-group">${recents.map(r => html`<button type="button" key=${r.kind + r.id} class="phone-drawer-item phone-drawer-recent" onClick=${() => { closePhoneDrawer(); r.kind === 'agent' ? openSession(r.id) : go('chat', r.id); }}>
            <span class="phone-recent-mark" aria-hidden="true">${r.kind === 'agent' ? html`<${CliMark} mode=${r.mode} size="xs" />` : html`<${Icon} n="chat" />`}</span><span class="trunc">${r.title}</span>${r.working && html`<i class="phone-recent-dot on" aria-hidden="true"></i>`}</button>`)}</div>`}
        <h2>${t('app.shell.navigation')}</h2>
        <div class="phone-drawer-group">${primary.map(item)}</div>
        <h2>Loom</h2>
        <div class="phone-drawer-group">
          <a class="phone-drawer-item phone-drawer-engine" href="#/engines" aria-current=${sec === 'engines' ? 'page' : undefined} onClick=${closePhoneDrawer}>
            <${Icon} n="gauge" /><span><b>${t('engines.title')}</b><small class="trunc">${[engLabel, engSub].filter(Boolean).join(' · ')}</small></span><i class=${cls('dot', tone)}></i>
          </a>
          ${space.map(item)}
        </div>
      </nav>
      <footer class="phone-drawer-foot">
        <a class="icon-btn phone-drawer-settings" href="#/settings" aria-label=${t('app.palette.reglages')} aria-current=${sec === 'settings' ? 'page' : undefined} onClick=${closePhoneDrawer}><${Icon} n="gear" /></a>
        <button type="button" class="phone-fab phone-drawer-new" onClick=${() => { closePhoneDrawer(); agents.set({ creating: { type: 'chat' } }); }}><${Icon} n="plus" />${t('side.new_session')}</button>
      </footer>
    </aside>
    <button type="button" class="phone-drawer-close" aria-label=${t('ui.dialog.fermer')} onClick=${closePhoneDrawer}></button>
  </div></${Portal}>`;
}
