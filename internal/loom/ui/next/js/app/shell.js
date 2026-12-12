// Shell for Loom v2: left icon rail + unified Sessions (Terminals) sidebar
// (switches to the Files tree when browsing Files).
import { t } from '../core/i18n.js';
import { html, useState, useStore, useEffect } from '../core/lib.js';
import { Icon, LoomMark } from '../ui/icons.js';
import { app, go } from '../core/state.js';
import { NAV_ITEMS } from './routes.js';
import { groupOf } from './sections.js';
import { Activity } from './activity.js';
import { loomApprovals } from './approvals.js';
import { openPalette } from './palette.js';
import { openTerminalWith, NewTerminal } from '../features/terminals/page.js';
import { TerminalList } from './side-terminals.js';
import { SLOT_ID } from './side-slot.js';

export function useShortcuts() {
  useEffect(() => {
    const key = e => {
      const mod = e.metaKey || e.ctrlKey, k = e.key.toLowerCase();
      if (mod && !e.shiftKey && k === 'k') { e.preventDefault(); openPalette(); }
      else if (mod && e.shiftKey && k === 'o') { e.preventDefault(); openTerminalWith({}); }
    };
    addEventListener('keydown', key);
    return () => removeEventListener('keydown', key);
  }, []);
}

const RAIL_ORDER = ['top', 'mid', 'end'];

function Rail({ route, waiting }) {
  const isActive = r => groupOf(route.section)?.id === r.id;
  const groups = RAIL_ORDER.map(k => NAV_ITEMS.filter(r => r.rail === k)).filter(g => g.length);
  return html`<nav class="side-rail" aria-label=${t('app.shell.navigation')}>
    <a class="rail-brand" href="#/machines" aria-label=${t('app.shell.loom')}><${LoomMark} /></a>
    ${groups.map((g, i) => html`${i > 0 && html`<i class="rail-sep" aria-hidden="true"></i>`}${g.map(r => html`<a class="rail-btn" href=${r.href} key=${r.id}
      aria-current=${isActive(r) ? 'page' : undefined} aria-label=${r.nav.label} data-tip=${r.nav.label}><${Icon} n=${r.nav.icon} />
      ${r.id === 'terminals' && waiting > 0 && html`<em class="rail-n">${waiting}</em>`}</a>`)}`)}
    <span class="grow"></span>
    <span class="rail-act"><${Activity} /></span>
    <a class="rail-btn" href="#/settings" aria-label=${t('app.shell.reglages')} data-tip=${t('app.shell.reglages')} aria-current=${route.section === 'settings' ? 'page' : undefined}><${Icon} n="gear" /></a>
  </nav>`;
}

export function Sidebar() {
  const route = useStore(app, s => s.route);
  const waiting = useStore(loomApprovals, s => s.items.length);
  const [newTerm, setNewTerm] = useState(false);
  const isFiles = route.section === 'files';
  const title = isFiles ? t('files.title') : t('mobile.sessions');
  return html`<div class="side-wrap">
    <${Rail} route=${route} waiting=${waiting} />
    <aside class="side" aria-label=${title}>
      <div class="side-title-row">
        <span class="side-title"><span>${title}</span></span>
        <span class="grow"></span>
        <button type="button" class="icon-btn" aria-label=${t('app.shell.rechercher')} title=${t('app.shell.rechercher_ctrl_k')} onClick=${openPalette}><${Icon} n="search" /></button>
      </div>
      ${!isFiles && html`<button type="button" class="side-new-row" onClick=${() => setNewTerm(true)}>
        <${Icon} n="plus" /><span>${t('terminals.page.nouveau_terminal')}</span>
      </button>`}
      ${isFiles
        ? html`<div class="side-slot" id=${SLOT_ID} key="slot"></div>`
        : html`<${TerminalList} />`}
    </aside>
    ${newTerm && html`<${NewTerminal} onClose=${() => setNewTerm(false)} />`}
  </div>`;
}
