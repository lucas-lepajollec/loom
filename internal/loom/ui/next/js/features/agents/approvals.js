import { t } from '../../core/i18n.js';
import { html, useRef, useState, useStore } from '../../core/lib.js';
import { toast } from '../../ui/dialog.js';
import { answerLoomApproval } from '../../app/approvals.js';
import { Tray } from '../conversation/kit.js';
import { terminalExcerpt } from '../conversation/turns.js';
import { agents, capsOf, cliOf, pendingFor } from './store.js';
import { answerApproval } from './actions.js';
import { api } from './client.js';

const LOOM_TITLE = {
  'mcp.tool:loom/loom_machine_run': 'agents.tray.loom_run',
  'mcp.tool:agents/start_session': 'agents.tray.loom_session',
};

function canAnswer(item, session) {
  return item.source === 'loom' || (!item.answerInTerminal && capsOf(session?.mode).approvals === 'answer');
}

function choicesFor(item, run) {
  if (item.source === 'loom') return [
    { label: t('approvals.allow'), primary: true, run: () => run(() => answerLoomApproval(item.policy, 'allow_once')) },
    { label: t('approvals.deny'), deny: true, run: () => run(() => answerLoomApproval(item.policy, 'deny')) },
  ];
  const options = item.options?.length ? item.options : [{ n: 1, label: t('agents.approval.approve') }];
  const choices = options.map((option, index) => ({ label: option.label, primary: index === 0 && item.kind !== 'question',
    run: () => run(() => answerApproval(item, item.options?.length ? { action: 'option', option: option.n } : { action: 'approve' })) }));
  if (item.kind !== 'question') choices.push({ label: t('agents.approval.deny'), deny: true,
    run: () => run(() => answerApproval(item, { action: 'deny' })) });
  return choices;
}

function TerminalContext({ item, expanded }) {
  const [capture, setCapture] = useState(null);
  const saved = terminalExcerpt(item.context);
  const onToggle = async event => {
    if (!event.currentTarget.open || saved || capture !== null) return;
    setCapture('');
    const result = await api.terminal(item.sessionId, 'tail=8000').catch(() => null);
    setCapture(terminalExcerpt(result?.terminalBuffer) || t('agents.approval.no_context'));
  };
  return html`<details class="cv-terminal-context" open=${expanded && !!saved} onToggle=${onToggle}>
    <summary>${t('agents.approval.terminal_context')}</summary>
    ${saved || capture ? html`<pre class="cv-tray-cmd">${saved || capture}</pre>` : html`<span class="spinner"></span>`}
  </details>`;
}

export function ApprovalTray({ item, session, onTerminal, expanded = false }) {
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const cli = cliOf(session?.mode).label;
  const run = async fn => {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    try { await fn(); }
    catch (e) { toast(e.code === 'CONFLICT' ? t('agents.approval.gone') : e.message, 'err'); }
    finally { inFlight.current = false; setBusy(false); }
  };
  const answerable = canAnswer(item, session);
  const question = item.kind === 'question';
  const title = question ? (item.message || item.toolSummary || t('agents.tray.question', { cli }))
    : item.source === 'loom' ? LOOM_TITLE[item.policy?.subject] ? t(LOOM_TITLE[item.policy.subject], { cli }) : item.message
    : item.toolName ? t('agents.tray.wants_tool', { cli, tool: item.toolName }) : t('agents.tray.wants', { cli });
  const detail = question ? '' : item.toolSummary || (item.source !== 'loom' && answerable ? item.message : '');
  const context = item.source !== 'loom' && (item.context || !answerable)
    ? html`<${TerminalContext} key=${item.id} item=${item} expanded=${expanded && !answerable} />` : null;
  const extra = !answerable && onTerminal && html`<button type="button" class="cv-choice primary" onClick=${onTerminal}>
    <span class="cv-choice-t">${t('agents.approval.open_terminal')}</span></button>`;
  return html`<${Tray} icon=${question ? 'info' : 'lock'} title=${title} detail=${detail} busy=${busy} vertical=${question}
    meta=${!answerable ? t('agents.approval.in_terminal') : ''} context=${context} choices=${answerable ? choicesFor(item, run) : []} extra=${extra} />`;
}

export function SessionApprovals({ session, onTerminal, items }) {
  const pending = useStore(agents, s => Object.fromEntries(pendingFor(s, session.id).map(item => [item.id, item])));
  const visible = items || Object.values(pending);
  if (!visible.length) return null;
  return html`<section class="cv-approval-stack" aria-label=${t('agents.attention.requests')}>
    ${visible.length > 1 && html`<b class="cv-approval-count">${t('agents.approval.pending_count', { n: visible.length })}</b>`}
    ${visible.map(item => html`<${ApprovalTray} key=${item.id} item=${item} session=${session} onTerminal=${onTerminal} expanded />`)}
  </section>`;
}
