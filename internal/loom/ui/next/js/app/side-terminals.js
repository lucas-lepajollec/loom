// Panneau des terminaux ouverts, affiché à côté des pages Machines et
// Terminaux : un terminal par ligne, comme une session.
import { html, useState, useEffect, useStore, cls } from '../core/lib.js';
import { t } from '../core/i18n.js';
import { get } from '../core/api.js';
import { visibleRefresh } from '../core/poll.js';
import { app } from '../core/state.js';
import { Icon } from '../ui/icons.js';

export function TerminalList() {
  const route = useStore(app, s => s.route);
  const [list, setList] = useState(null);
  const [names, setNames] = useState(new Map());
  useEffect(() => visibleRefresh(() => get('/api/terminals').then(r => setList((r.terminals || []).filter(x => typeof x.id === 'string'))).catch(() => setList(old => old || [])), 5000), [route.sub]);
  useEffect(() => {
    Promise.all([get('/api/machines').catch(() => null), get('/api/machines/local').catch(() => null)]).then(([m, local]) => {
      setNames(new Map([['local', local?.hostname || t('app.shell.cette_machine')], ...((m?.machines) || []).map(x => [x.id, x.name])]));
    });
  }, []);
  const current = route.section === 'terminals' ? (route.sub || list?.at(-1)?.id) : '';
  return html`<div class="side-sec grow ses">
    <div class="side-list">
      ${(list || []).map(term => html`<a key=${term.id} class=${cls('chat-link', 'ses-row', term.running && 'is-busy')} href=${'#/terminals/' + encodeURIComponent(term.id)}
          aria-current=${current === term.id ? 'page' : undefined} title=${term.command || ''}>
        <span class="ses-ico"><${Icon} n="terminal" /></span>
        <span class="ses-title">${term.title}</span>
        <small class="ses-when">${names.get(term.target) || term.target}</small>
      </a>`)}
      ${list && !list.length && html`<p class="ses-empty">${t('terminals.page.aucun_terminal_ouvert')}</p>`}
    </div>
  </div>`;
}
