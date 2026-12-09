// Accords demandés par Loom hors d'une discussion : un agent branché sur
// l'accès des agents attend ton accord (règle « Confirmer » des Autorisations)
// pour une commande ou une session. Quand l'agent tourne dans une session
// Codeman, la demande va dans sa conversation et « À traiter ». Pour les autres
// origines, « À traiter » ouvre la discussion ou offre la réponse directement.
import { html, createStore, useRef, useState } from '../core/lib.js';
import { t } from '../core/i18n.js';
import { get, post } from '../core/api.js';
import { toast } from '../ui/dialog.js';
import { agents } from '../features/agents/store.js';

export const loomApprovals = createStore({ items: [], discussions: [] });
let readVersion = 0;

export async function refreshLoomApprovals() {
  const revision = ++readVersion;
  const r = await get('/api/policy/pending', { timeout: 6000, retryAuth: false }).catch(() => null);
  if (revision !== readVersion || !r || !Array.isArray(r.requests)) return;
  const all = Array.isArray(r.requests) ? r.requests.filter(i => i && i.session_id && i.request_id) : [];
  loomApprovals.set({ items: all.filter(i => !i.agent_session && !i.in_discussion), discussions: all.filter(i => i.in_discussion) });
  agents.set({ policy: all.filter(i => i.agent_session).map(asAgentRequest) });
}

// Même forme qu'une demande de Codeman, pour la conversation, « À traiter » et
// l'état de la session.
function asAgentRequest(i) {
  return { id: 'loom:' + i.request_id, source: 'loom', sessionId: i.agent_session, kind: 'permission',
    message: TITLES()[i.subject] || i.subject || t('approvals.other'), toolSummary: i.detail || '', createdAt: i.created_at, policy: i };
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
  'mcp.tool:loom/loom_machine_run': t('approvals.run'),
  'mcp.tool:agents/start_session': t('approvals.session'),
  'mcp.manage': t('approvals.mcp_register'),
  'skills.manage': t('approvals.skill_edit'),
  'connections.manage': t('approvals.connection_change'),
  'node.terminal': t('approvals.terminal'),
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
