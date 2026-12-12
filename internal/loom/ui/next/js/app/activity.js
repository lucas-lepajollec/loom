// Activity popover in the rail: shows pending approvals and available Loom updates.
import { html, useState, useEffect, useRef, useStore, cls } from '../core/lib.js';
import { t } from '../core/i18n.js';
import { get } from '../core/api.js';
import { visibleRefresh } from '../core/poll.js';
import { Icon } from '../ui/icons.js';
import { Popover } from '../ui/controls.js';
import { loomApprovals, LoomApproval } from './approvals.js';
import { go } from '../core/state.js';

export function Activity() {
  const approvals = useStore(loomApprovals, s => s.items);
  const [update, setUpdate] = useState(null);
  const [open, setOpen] = useState(false);
  const btn = useRef();

  useEffect(() => visibleRefresh(() => {
    get('/api/update', { retryAuth: false }).then(r => setUpdate(r?.available ? r : null)).catch(() => {});
  }, 60 * 60 * 1000), []);

  const count = approvals.length + (update ? 1 : 0);

  return html`<div class="act-wrap">
    <button ref=${btn} type="button" class=${cls('rail-btn', count > 0 && 'has-act')} aria-label=${t('notify.title')} data-tip=${t('notify.title')} onClick=${() => setOpen(o => !o)}>
      <${Icon} n="bell" />
      ${count > 0 && html`<em class="rail-n">${count}</em>`}
    </button>
    ${open && html`<${Popover} anchor=${btn.current} onClose=${() => setOpen(false)} class="act-pop">
      <div class="act-head"><b>${t('notify.title')}</b></div>
      <div class="act-list">
        ${approvals.map(item => html`<${LoomApproval} key=${item.request_id} item=${item} />`)}
        ${update && html`<button type="button" class="act-row" onClick=${() => { setOpen(false); go('settings', 'about'); }}>
          <${Icon} n="refresh" /><span>${t('v2.activity.update_avail', { version: update.latest || '' })}</span>
        </button>`}
        ${!count && html`<p class="muted act-empty">${t('v2.common.all_clear')}</p>`}
      </div>
    </${Popover}>`}
  </div>`;
}
