// Route registry for Loom v2.
import { html, useState, useEffect } from '../core/lib.js';
import { GROUPS } from './sections.js';

function lazyPage(load) {
  let resolved = null;
  let pending = null;
  return function LazyPage(props) {
    const [loaded, setLoaded] = useState(() => resolved);
    const [err, setErr] = useState(null);
    useEffect(() => {
      if (resolved) return;
      let alive = true;
      (pending ||= load()).then(
        C => { resolved = C; if (alive) setLoaded(() => C); },
        e => { pending = null; if (alive) setErr(e); },
      );
      return () => { alive = false; };
    }, []);
    if (err) throw err;
    const Comp = loaded;
    if (!Comp) return html`<div class="view page"><div class="cm-blank"><span class="spinner"></span></div></div>`;
    return html`<${Comp} ...${props} />`;
  };
}

export const ROUTES = [
  { id: 'machines', page: lazyPage(() => import('../features/machines/page.js').then(m => m.MachinesPage)) },
  { id: 'terminals', page: lazyPage(() => import('../features/terminals/page.js').then(m => m.TerminalsPage)) },
  { id: 'files', page: lazyPage(() => import('../features/files/page.js').then(m => m.FilesPage)) },
  { id: 'local', page: lazyPage(() => import('../features/local/page.js').then(m => m.LocalPage)) },
  { id: 'agents', page: lazyPage(() => import('../features/agents/page.js').then(m => m.AgentsPage)) },
  { id: 'quotas', page: lazyPage(() => import('../features/usage/page.js').then(m => m.QuotasPage)) },
  { id: 'cloud', page: lazyPage(() => import('../features/cloud/page.js').then(m => m.CloudPage)) },
  { id: 'connections', page: lazyPage(() => import('../features/connections/page.js').then(m => m.ConnectionsPage)) },
  { id: 'settings', page: lazyPage(() => import('../features/settings/page.js').then(m => m.SettingsPage)) },
];

export const pageFor = id => (ROUTES.find(r => r.id === id) || {}).page;
export const NAV_ITEMS = GROUPS.map(g => ({
  id: g.id,
  rail: g.rail,
  href: '#/' + g.tabs[0][0],
  nav: { get label() { return g.label; }, icon: g.icon },
}));
