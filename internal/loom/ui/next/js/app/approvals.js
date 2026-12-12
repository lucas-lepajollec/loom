import { html, createStore, useRef, useState } from '../core/lib.js';
import { t } from '../core/i18n.js';
import { get, post } from '../core/api.js';
import { toast } from '../ui/dialog.js';

export const loomApprovals = createStore({ items: [] });
let readVersion = 0;

export async function refreshLoomApprovals() {
  const revision = ++readVersion;
  const r = await get('/api/policy/pending', { timeout: 6000, retryAuth: false }).catch(() => null);
  if (revision !== readVersion || !r || !Array.isArray(r.requests)) return;
  const all = r.requests.filter(i => i && i.session_id && i.request_id);
  loomApprovals.set({ items: all });
}

export async function answerLoomApproval(item, decision) {
  try {
    const r = await post('/api/workspace/sessions/' + encodeURIComponent(item.session_id) + '/requests/' + encodeURIComponent(item.request_id), { decision });
    if (r?.ok === false) throw new Error(r.error || t('approvals.failed'));
  } finally {
    await refreshLoomApprovals();
  }
}

const TITLES = () => ({
  'skills.manage': t('approvals.skill_edit'),
  'connections.manage': t('approvals.connection_change'),
  'node.terminal': t('approvals.terminal'),
  'control.action': t('approvals.run'),
});

export function LoomApproval({ item, class: c = '' }) {
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const title = TITLES()[item.subject];
  const answer = async decision => {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    await answerLoomApproval(item, decision).catch(e => toast(e.message || t('approvals.failed'), 'err'));
    inFlight.current = false;
    setBusy(false);
  };
  return html`<article class=${'loom-approval ' + c}>
    <b>${title || t('approvals.other')}</b>
    ${!title && html`<small class="mono">${item.subject}</small>`}
    ${item.detail && html`<code class="mono">${item.detail}</code>`}
    <div class="loom-approval-acts">
      <button type="button" class="btn sm" disabled=${busy} onClick=${() => answer('deny')}>${t('approvals.deny')}</button>
      <button type="button" class="btn sm primary" disabled=${busy} onClick=${() => answer('allow_once')}>${t('approvals.allow')}</button>
    </div>
  </article>`;
}
