// Panneau latéral des terminaux ouverts : un terminal par ligne, fermeture rapide au survol.
import { html, useState, useEffect, useStore, cls } from '../core/lib.js';
import { t } from '../core/i18n.js';
import { get, post } from '../core/api.js';
import { visibleRefresh } from '../core/poll.js';
import { app, go } from '../core/state.js';
import { Icon } from '../ui/icons.js';
import { toast } from '../ui/dialog.js';

export function notifyTerminalsChanged() {
  try { window.dispatchEvent(new CustomEvent('loom:terminals')); } catch (_) {}
}

export function TerminalList() {
  const route = useStore(app, s => s.route);
  const [list, setList] = useState(null);
  const [names, setNames] = useState(new Map());

  const load = () => get('/api/terminals')
    .then(r => setList((r.terminals || []).filter(x => typeof x.id === 'string')))
    .catch(() => setList(old => old || []));

  useEffect(() => visibleRefresh(load, 5000), [route.sub]);
  useEffect(() => {
    const onChange = () => { load(); };
    window.addEventListener('loom:terminals', onChange);
    return () => window.removeEventListener('loom:terminals', onChange);
  }, []);
  useEffect(() => {
    Promise.all([get('/api/machines').catch(() => null), get('/api/machines/local').catch(() => null)]).then(([m, local]) => {
      setNames(new Map([['local', local?.hostname || t('app.shell.cette_machine')], ...((m?.machines) || []).map(x => [x.id, x.name])]));
    });
  }, []);

  const current = route.section === 'terminals' ? (route.sub || list?.at(-1)?.id) : '';

  const closeTerm = async (e, term) => {
    e.preventDefault();
    e.stopPropagation();
    const res = await post('/api/terminals/close', { id: term.id }).catch(err => ({ ok: false, error: err.message }));
    if (!res.ok && res.status !== 404) return toast(res.error || t('common.error'), 'err');
    const remaining = (list || []).filter(x => x.id !== term.id);
    setList(remaining);
    notifyTerminalsChanged();
    if (route.section === 'terminals' && current === term.id) {
      if (remaining.length) go('terminals', remaining.at(-1).id);
      else go('machines');
    }
  };

  return html`<div class="side-sec grow ses">
    <div class="side-list">
      ${(list || []).map(term => html`<div key=${term.id}
          role="button"
          tabIndex="0"
          class=${cls('chat-link', 'ses-row', term.running && 'is-busy')}
          aria-current=${current === term.id ? 'page' : undefined}
          title=${term.command || ''}
          onClick=${() => go('terminals', term.id)}
          onKeyDown=${e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); go('terminals', term.id); } }}>
        <span class="ses-ico"><${Icon} n="terminal" /></span>
        <span class="ses-title">${term.title}</span>
        <small class="ses-when">${names.get(term.target) || term.target}</small>
        <button type="button" class="icon-btn more" aria-label=${t('terminals.page.fermer_2') + term.title}
            title=${t('terminals.page.fermer_2') + term.title} onClick=${e => closeTerm(e, term)}>
          <${Icon} n="close" />
        </button>
      </div>`)}
      ${list && !list.length && html`<p class="ses-empty">${t('terminals.page.aucun_terminal_ouvert')}</p>`}
    </div>
  </div>`;
}
