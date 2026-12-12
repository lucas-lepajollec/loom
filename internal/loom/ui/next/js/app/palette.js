import { t } from '../core/i18n.js';
import { html, useState, useEffect, useRef, useStore, cls } from '../core/lib.js';
import { Icon } from '../ui/icons.js';
import { Portal } from '../ui/dialog.js';
import { app, go, setTheme } from '../core/state.js';
import { get } from '../core/api.js';
import { openTerminalWith } from '../features/terminals/page.js';

export const openPalette = () => app.set({ palette: true });

export function Palette() {
  const open = useStore(app, s => s.palette);
  const [q, setQ] = useState('');
  const [idx, setIdx] = useState(0);
  const [terms, setTerms] = useState([]);
  const [machines, setMachines] = useState([]);
  const input = useRef();
  const close = () => { app.set({ palette: false }); setQ(''); setIdx(0); };

  useEffect(() => {
    if (!open) return;
    setTimeout(() => input.current?.focus(), 0);
    get('/api/terminals').then(r => setTerms(r.terminals || [])).catch(() => {});
    get('/api/machines').then(r => setMachines(r.machines || [])).catch(() => {});
  }, [open]);

  if (!open) return null;

  const items = [
    { group: t('app.shell.navigation'), icon: 'server', label: t('settings.page.machines'), run: () => go('machines') },
    { group: t('app.shell.navigation'), icon: 'terminal', label: t('terminals.page.terminaux'), run: () => go('terminals') },
    { group: t('app.shell.navigation'), icon: 'folder', label: t('files.title'), run: () => go('files') },
    { group: t('app.shell.navigation'), icon: 'chip', label: t('local.page.bibliotheque'), run: () => go('local') },
    { group: t('app.shell.navigation'), icon: 'agent', label: t('agents.title'), run: () => go('agents') },
    { group: t('app.shell.navigation'), icon: 'chart', label: t('quotas.title'), run: () => go('quotas') },
    { group: t('app.shell.navigation'), icon: 'globe', label: t('app.routes.cloud'), run: () => go('cloud') },
    { group: t('app.shell.navigation'), icon: 'plug', label: t('agents.links.title'), run: () => go('connections') },
    { group: t('app.shell.navigation'), icon: 'gear', label: t('settings.page.reglages'), run: () => go('settings') },
    { group: 'Actions', icon: 'plus', label: t('terminals.page.nouveau_terminal'), run: () => openTerminalWith({}) },
    { group: 'Actions', icon: 'terminal', label: 'Lancer Claude Code (terminal backup)', run: () => openTerminalWith({ target: 'local', command: 'claude', title: 'Claude Code' }) },
    { group: 'Actions', icon: 'sun', label: t('settings.page.theme') + ' · ' + (app.get().theme === 'dark' ? t('settings.page.clair') : t('settings.page.sombre')), run: () => setTheme(app.get().theme === 'dark' ? 'light' : 'dark') },
    ...terms.map(term => ({ group: t('mobile.sessions'), icon: 'terminal', label: term.title || term.id, note: term.target, run: () => go('terminals', term.id) })),
    ...machines.map(m => ({ group: t('settings.page.machines'), icon: 'server', label: m.name || m.hostname, note: m.host, run: () => go('machines', m.id) })),
  ];

  const needle = q.trim().toLowerCase();
  const filtered = needle ? items.filter(it => (it.label + ' ' + (it.note || '') + ' ' + it.group).toLowerCase().includes(needle)) : items;
  const pick = it => { if (!it) return; close(); it.run(); };
  const onKey = e => {
    if (e.key === 'Escape') { e.preventDefault(); close(); }
    else if (e.key === 'ArrowDown') { e.preventDefault(); setIdx(i => Math.min(filtered.length - 1, i + 1)); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); setIdx(i => Math.max(0, i - 1)); }
    else if (e.key === 'Enter') { e.preventDefault(); pick(filtered[idx] || filtered[0]); }
  };

  return html`<${Portal}><div class="pal-scrim" onClick=${e => e.target === e.currentTarget && close()}>
    <div class="pal" role="dialog" aria-modal="true" aria-label=${t('app.palette.rechercher')} onKeyDown=${onKey}>
      <div class="pal-in"><${Icon} n="search" /><input ref=${input} value=${q} placeholder=${t('app.palette.rechercher')} onInput=${e => { setQ(e.target.value); setIdx(0); }} /></div>
      <div class="pal-list">
        ${filtered.map((it, i) => html`<button type="button" key=${it.group + it.label + i} class=${cls('pal-row', i === idx && 'on')} onClick=${() => pick(it)}>
          <${Icon} n=${it.icon} /><span class="trunc">${it.label}</span><span class="grow"></span>${it.note && html`<small class="muted mono">${it.note}</small>`}
        </button>`)}
        ${!filtered.length && html`<div class="pal-empty muted">${t('common.not_found')}</div>`}
      </div>
    </div>
  </div></${Portal}>`;
}
