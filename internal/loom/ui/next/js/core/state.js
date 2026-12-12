// Global state for Loom v2: route, theme, server info, hardware, palette.
import { createStore } from './lib.js';
import { get } from './api.js';
import { visibleRefresh, singleFlight } from './poll.js';
import { validShape, validData } from './shape.js';
import { isPhone } from './viewport.js';

const initialRoute = parseRoute();
const observation = url => value => value === null || validData(value, url);

export const app = createStore({
  route: initialRoute,
  theme: localStorage.getItem('loom-theme') || 'dark',
  palette: false,
  welcome: false,
  status: null,
  serverInfo: null,
  ram: null,
  unavailable: {},
}, {
  status: observation('/api/status'),
  serverInfo: observation('/api/ping'),
  ram: observation('/api/ram'),
  unavailable: {},
  welcome: false,
});

// ---------- routes : #/section/sous-section/id ----------
export function parseRoute() {
  const [section, sub, id] = location.hash.replace(/^#\/?/, '').split('/').map(part => {
    try { return decodeURIComponent(part); } catch (_) { return part; }
  });
  if (section === 'settings' && sub === 'machines') {
    history.replaceState(null, '', '#/machines' + (id ? '/' + encodeURIComponent(id) : ''));
    return { section: 'machines', sub: id || '', id: '' };
  }
  if (section === 'startup') {
    history.replaceState(null, '', '#/settings/startup');
    return { section: 'settings', sub: 'startup', id: '' };
  }
  if (section === 'sessions') {
    return { section: 'terminals', sub: sub || '', id: id || '' };
  }
  if (section === 'usage') {
    return { section: 'quotas', sub: sub || '', id: id || '' };
  }
  if (['chat', 'inbox', 'more', 'voice', 'jarvis', 'engines', 'market', 'harnesses', 'tools', 'workspaces'].includes(section)) {
    return { section: 'machines', sub: '', id: '' };
  }
  return { section: section || (isPhone() ? 'terminals' : 'machines'), sub: sub || '', id: id || '' };
}

export function go(section, sub, id) {
  const hash = '#/' + [section, sub, id].filter(Boolean).map(encodeURIComponent).join('/');
  if (location.hash !== hash) location.hash = hash; else app.set({ route: parseRoute() });
}

function markBack(available) {
  if (history.state?.loomBack === undefined) history.replaceState({ ...history.state, loomBack: available }, '');
}
if (isPhone()) markBack(false);

addEventListener('hashchange', () => {
  const route = parseRoute();
  if (isPhone()) markBack(true);
  app.set({ route });
});

globalThis.matchMedia?.('(max-width: 760px)').addEventListener('change', () => {
  if (!location.hash) app.set({ route: parseRoute() });
});

export function phoneTab({ section, sub, id }) {
  if (section === 'terminals' && !sub) return 'terminals';
  if (section === 'machines' && !sub) return 'machines';
  if (section === 'files' && !id) return 'files';
  if (section === 'quotas' || section === 'cloud') return 'quotas';
  return '';
}

export function phoneDrawerSection({ section, sub }) {
  if (section === 'settings' && sub) return false;
  return ['local', 'agents', 'cloud', 'connections', 'settings'].includes(section);
}

export function phoneParent({ section, sub }) {
  if (section === 'machines' && sub) return 'machines';
  if (section === 'settings' && sub) return 'settings';
  if (section === 'terminals' && sub) return 'terminals';
  return '';
}

export function phoneBack() {
  const route = app.get().route;
  const destination = phoneParent(route);
  if (destination) return go(destination);
  if (history.state?.loomBack) return history.back();
  const { section, id } = route;
  const parent = section === 'files' && id ? 'files' : 'machines';
  history.replaceState({ ...history.state, loomBack: false }, '', '#/' + parent);
  app.set({ route: parseRoute() });
}

// ---------- theme ----------
export function setTheme(localT) {
  document.documentElement.dataset.theme = localT;
  try { localStorage.setItem('loom-theme', localT); } catch (_) {}
  const meta = document.querySelector('meta[name=theme-color]');
  if (meta) meta.content = localT === 'light' ? '#ffffff' : '#101012';
  app.set({ theme: localT });
}

// ---------- polling ----------
function unavailable(key, failed) {
  if (app.get().unavailable[key] !== failed) app.set({ unavailable: { ...app.get().unavailable, [key]: failed } });
}

async function read(key, url, shape, project = v => v) {
  try {
    const value = await get(url, { timeout: 6000, retryAuth: false });
    if (!validShape(value, shape) || !validData(value, url)) throw new Error('Invalid observation');
    const next = project(value);
    if (JSON.stringify(app.get()[key]) !== JSON.stringify(next)) app.set({ [key]: next });
    unavailable(key, false);
    return value;
  } catch (_) { unavailable(key, true); return null; }
}

export const refreshStatus = singleFlight(() => Promise.allSettled([
  read('status', '/api/status', {}),
  read('serverInfo', '/api/ping', {}),
]));

export const refreshHardware = singleFlight(async () => {
  if (!document.hidden) await Promise.allSettled([read('ram', '/api/ram', {})]);
});

// Compat no-ops for any component calling legacy refresh helpers
export const refreshEngineNode = () => Promise.resolve(null);
export const refreshLibrary = () => Promise.resolve(null);
export const refreshNav = () => Promise.resolve(null);
export const refreshWorkspace = () => Promise.resolve(null);

let pollingStarted = false;
export function startPolling() {
  if (pollingStarted) return;
  pollingStarted = true;
  visibleRefresh(refreshStatus, 15000);
  visibleRefresh(refreshHardware, 10000);
}
