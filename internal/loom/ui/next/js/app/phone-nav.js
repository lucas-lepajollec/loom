import { html, useStore, useEffect, useState, useRef, cls, createStore } from '../core/lib.js';
import { t } from '../core/i18n.js';
import { app, phoneBack, phoneTab, go } from '../core/state.js';
import { get } from '../core/api.js';
import { openPalette } from './palette.js';
import { Icon, LoomMark } from '../ui/icons.js';
import { Portal } from '../ui/dialog.js';

export const phoneDrawer = createStore({ open: false });
export const openPhoneDrawer = () => phoneDrawer.set({ open: true });
export const closePhoneDrawer = () => phoneDrawer.set({ open: false });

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
    : parent === 'terminals' ? t('mobile.sessions')
    : parent === 'settings' ? t('settings.page.reglages') : t('mobile.back');
  return html`<a class="icon-btn phone-back phone-back-link" href=${'#/' + parent} aria-label=${label}><${Icon} n="left" /></a>`;
}

export function PhoneTabs({ route, count }) {
  const active = phoneTab(route);
  if (!active) return null;
  const tabs = [
    ['terminals', 'terminals', 'terminal', t('mobile.sessions')],
    ['machines', 'machines', 'server', t('settings.machines.machines')],
    ['files', 'files', 'folder', t('files.title')],
    ['quotas', 'quotas', 'chart', t('quotas.title')],
  ];
  const index = Math.max(0, tabs.findIndex(([id]) => id === active));
  return html`<nav class="phone-tabs" aria-label=${t('app.shell.navigation')} style=${'--tab:' + index}>
    <span class="phone-tab-ind" aria-hidden="true"></span>
    ${tabs.map(([id, href, icon, label]) => html`<a key=${id} href=${'#/' + href} aria-current=${id === active ? 'page' : undefined}>
      <${Icon} n=${icon} /><span>${label}</span>
      ${id === 'terminals' && count > 0 && html`<span class="phone-badge">${count}</span>`}
    </a>`)}
  </nav>`;
}

export function PhoneDrawerMenu({ route, count }) {
  const open = useStore(phoneDrawer, s => s.open);
  const [shown, setShown] = useState(open);
  const [recentTerms, setRecentTerms] = useState([]);
  const serverInfo = useStore(app, s => s.serverInfo);

  useEffect(() => { if (open) closePhoneDrawer(); }, [route.section, route.sub, route.id]);
  useEffect(() => {
    if (!open) return;
    get('/api/terminals').then(r => setRecentTerms((r.terminals || []).slice(0, 4))).catch(() => {});
  }, [open]);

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

  const sec = route.section;
  const primary = [
    ['terminals', 'terminal', t('mobile.sessions'), sec === 'terminals', count],
    ['machines', 'server', t('settings.machines.machines'), sec === 'machines', 0],
    ['files', 'folder', t('files.title'), sec === 'files', 0],
    ['quotas', 'chart', t('quotas.title'), sec === 'quotas', 0],
  ];
  const space = [
    ['local', 'chip', t('local.page.bibliotheque'), sec === 'local', 0],
    ['agents', 'agent', t('agents.title'), sec === 'agents', 0],
    ['cloud', 'globe', t('app.routes.cloud'), sec === 'cloud', 0],
    ['connections', 'plug', t('agents.links.title'), sec === 'connections', 0],
  ];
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
        ${recentTerms.length > 0 && html`<h2>${t('mobile.recent')}</h2>
          <div class="phone-drawer-group">${recentTerms.map(term => html`<button type="button" key=${term.id} class="phone-drawer-item phone-drawer-recent" onClick=${() => { closePhoneDrawer(); go('terminals', term.id); }}>
            <span class="phone-recent-mark" aria-hidden="true"><${Icon} n="terminal" /></span><span class="trunc">${term.title}</span>${term.running && html`<i class="phone-recent-dot on" aria-hidden="true"></i>`}</button>`)}</div>`}
        <h2>${t('app.shell.navigation')}</h2>
        <div class="phone-drawer-group">${primary.map(item)}</div>
        <h2>Loom</h2>
        <div class="phone-drawer-group">${space.map(item)}</div>
      </nav>
      <footer class="phone-drawer-foot">
        <a class="phone-drawer-item" href="#/settings" aria-current=${sec === 'settings' ? 'page' : undefined} onClick=${closePhoneDrawer}>
          <${Icon} n="gear" /><span>${t('settings.page.reglages')}</span>
          ${serverInfo?.version && html`<small class="mono muted">${serverInfo.version}</small>`}
        </a>
      </footer>
    </aside>
    <button type="button" class="phone-drawer-close" aria-label=${t('ui.dialog.fermer')} onClick=${closePhoneDrawer}></button>
  </div></${Portal}>`;
}
