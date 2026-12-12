import { t } from '../core/i18n.js';
import { html, render, useStore, useEffect, cls } from '../core/lib.js';
import { visibleRefresh } from '../core/poll.js';
import { loomApprovals, refreshLoomApprovals } from './approvals.js';
import { Component } from 'preact';
import { AmbientField } from '../ui/ambient.js';
import { app, phoneParent, phoneDrawerSection, phoneTab, startPolling, setTheme } from '../core/state.js';
import { usePhone } from '../core/viewport.js';
import { Layers } from '../ui/dialog.js';
import { Lightbox } from '../ui/lightbox.js';
import { Viewer } from '../features/previews/viewer.js';
import { Sidebar, useShortcuts } from './shell.js';
import { Placeholder } from './placeholder.js';
import { pageFor } from './routes.js';
import { Palette } from './palette.js';
import { initLang } from '../core/i18n.js';
import { Welcome, initWelcome } from '../features/onboarding/welcome.js';
import { authStatus } from '../core/api.js';
import { AccessScreen } from './access.js';
import { initTouch } from './touch.js';
import { BackButton, BurgerButton, PhoneBackLink, PhoneDrawerMenu, PhoneHeader, PhoneTabs } from './phone-nav.js';
import { groupOf } from './sections.js';

class PageGuard extends Component {
  constructor(props) { super(props); this.state = { error: null }; }
  static getDerivedStateFromError(error) { return { error }; }
  componentDidCatch(error) { reportClientError(error, 'page ' + this.props.name); }
  componentDidUpdate(prev) { if (this.state.error && prev.sub !== this.props.sub) this.setState({ error: null }); }
  render() {
    const e = this.state.error;
    if (!e) return this.props.children;
    return html`<div class="view page">${this.props.back && html`<header class="phone-subhead"><${BackButton} /></header>`}<div class="page-in"><div class="card pad page-crash">
      <h3>${t('app.crash.title')}</h3><p class="note">${t('app.crash.note')}</p>
      <pre class="mono">${String(e && e.message || e).slice(0, 400)}${e && e.stack ? '\n' + String(e.stack).split('\n').slice(1, 4).join('\n') : ''}</pre>
      <button class="btn" onClick=${() => this.setState({ error: null })}>${t('app.crash.retry')}</button></div></div></div>`;
  }
}

let errorBar = null;
export function reportClientError(error, where) {
  try {
    const msg = (where ? where + ': ' : '') + String(error && error.message || error).slice(0, 300);
    console.error('[loom]', msg, error);
    if (matchMedia('(max-width: 760px)').matches) return;
    if (!errorBar) {
      errorBar = document.createElement('div');
      errorBar.className = 'client-error';
      errorBar.addEventListener('click', () => { errorBar.remove(); errorBar = null; });
      document.body.appendChild(errorBar);
    }
    errorBar.textContent = '⚠ ' + msg + ' — ' + t('app.crash.dismiss');
  } catch (_) {}
}

const ownScript = file => { try { const u = new URL(file, location.href); return u.origin === location.origin && u.pathname.startsWith('/next/'); } catch (_) { return false; } };
window.addEventListener('error', e => { if (e.error && ownScript(e.filename)) reportClientError(e.error); });
window.addEventListener('unhandledrejection', e => { const r = e.reason; if (r && r.name !== 'AbortError') reportClientError(r); });

function Main({ route, phone }) {
  const Page = pageFor(route.section) || Placeholder;
  const parent = phone && phoneParent(route);
  const drawerSec = phone && phoneDrawerSection(route);
  const managed = !!(parent || drawerSec);
  const group = managed && groupOf(route.section);
  const title = drawerSec
    ? (group ? group.label : route.section === 'settings' ? t('settings.page.reglages') : '')
    : '';
  const ownHeader = ['files', 'terminals', 'machines', 'quotas'].includes(route.section);
  const showAmbient = !phone && !['files', 'terminals'].includes(route.section);
  return html`<main class=${cls('main', managed && 'phone-management', showAmbient && 'with-ambient')}>
    ${showAmbient && html`<${AmbientField} variant="page" />`}
    ${parent ? html`<${PhoneHeader} lead=${html`<${PhoneBackLink} parent=${parent} />`} actions=${html`<${BurgerButton} />`} />`
    : drawerSec ? html`<${PhoneHeader} title=${title} />`
    : phone && !phoneTab(route) && !ownHeader && html`<${PhoneHeader} lead=${html`<${BackButton} />`} actions=${html`<${BurgerButton} />`} />`}
    <${PageGuard} key=${route.section} name=${route.section} sub=${route.sub || ''} back=${phone && ownHeader}><${Page} route=${route} /></${PageGuard}></main>`;
}

function App() {
  const route = useStore(app, s => s.route);
  const phone = usePhone();
  const count = useStore(loomApprovals, s => s.items.length);
  useEffect(() => visibleRefresh(refreshLoomApprovals, 5000), []);
  useShortcuts();
  return html`<div class=${cls('app', phone && 'phone-app')}>
    ${!phone && html`<${Sidebar} />`}
    <${Main} route=${route} phone=${phone} />
    ${phone && html`<${PhoneTabs} route=${route} count=${count} />`}
    ${phone && html`<${PhoneDrawerMenu} route=${route} count=${count} />`}
    <${Palette} />
    <${Layers} />
    <${Lightbox} />
    <${Viewer} />
    <${Welcome} />
  </div>`;
}

setTheme(app.get().theme);
async function boot() {
  const root = document.getElementById('app');
  try {
    const status = await authStatus();
    if (!status.authenticated) { render(html`<${AccessScreen} status=${status} onDone=${boot} />`, root); return; }
    render(html`<${App} />`, root);
    initLang(); startPolling(); initWelcome();
    if (window.isSecureContext) navigator.serviceWorker?.register('/sw.js', { scope: '/' }).catch(() => {});
  } catch (_) {
    render(html`<div class="welcome" style="min-height:100dvh"><h1>Loom</h1><p role="alert">${t('access.unavailable')}</p><button class="btn" onClick=${boot}>${t('access.retry')}</button></div>`, root);
  }
}
initTouch();
boot();
