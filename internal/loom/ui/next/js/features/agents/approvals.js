import { t } from '../../core/i18n.js';
import { html, useRef, useState, useStore } from '../../core/lib.js';
import { toast } from '../../ui/dialog.js';
import { answerLoomApproval } from '../../app/approvals.js';
import { Tray } from '../conversation/kit.js';
import { terminalExcerpt } from '../conversation/turns.js';
import { agents, approvalsFor, capsOf, cliOf } from './store.js';
import { answerApproval } from './actions.js';
import { api } from './client.js';

const LOOM_TITLE = {
  'mcp.tool:loom/loom_machine_run': 'agents.tray.loom_run',
  'mcp.tool:agents/start_session': 'agents.tray.loom_session',
};

function canAnswer(item, session) {
  return item.source === 'loom' || (!item.answerInTerminal && capsOf(session?.mode).approvals === 'answer');
}

// Le dernier choix d'un dialogue est souvent déjà un refus : pas de doublon.
const DENY_LABEL = /^(no\b|non\b)|\b(cancel|deny|reject|refuser|annuler)\b/i;

// Les choix du CLI, tels qu'il les propose ; chaque option garde sa
// description. Échap ferme un menu et refuse une autorisation.
function choicesFor(item, run) {
  if (item.source === 'loom') return [
    { label: t('approvals.allow'), primary: true, run: () => run(() => answerLoomApproval(item.policy, 'allow_once')) },
    { label: t('approvals.deny'), deny: true, run: () => run(() => answerLoomApproval(item.policy, 'deny')) },
  ];
  const options = item.options?.length ? item.options : [{ n: 1, label: t('agents.approval.approve') }];
  const numbered = options.length > 2 || options.some(o => o.hint || o.label.length > 28);
  const choices = options.map((option, index) => ({ label: option.label, sub: option.hint, hint: numbered ? String(option.n) : '',
    primary: index === 0 && item.kind === 'permission', deny: DENY_LABEL.test(option.label) && index === options.length - 1,
    run: () => run(() => answerApproval(item, item.options?.length ? { action: 'option', option: option.n } : { action: 'approve' })) }));
  const last = options[options.length - 1];
  if (item.kind === 'menu') choices.push({ label: t('agents.approval.close'), quiet: true, run: () => run(() => answerApproval(item, { action: 'deny' })) });
  else if (item.kind !== 'question' && !DENY_LABEL.test(last.label)) choices.push({ label: t('agents.approval.deny'), deny: true,
    run: () => run(() => answerApproval(item, { action: 'deny' })) });
  return choices;
}

// Une carte se lit en liste dès qu'il y a plus de deux choix ou des choix longs.
const vertical = (item, choices) => item.kind === 'question' || item.kind === 'menu' || choices.length > 3 || choices.some(c => c.sub || c.label.length > 28);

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
  const question = item.kind === 'question', menu = item.kind === 'menu';
  const screen = item.source === 'screen';
  const title = question ? (item.message || item.toolSummary || t('agents.tray.question', { cli }))
    : menu ? (item.message || t('agents.tray.menu', { cli }))
    : item.source === 'loom' ? LOOM_TITLE[item.policy?.subject] ? t(LOOM_TITLE[item.policy.subject], { cli }) : item.message
    : item.toolName ? t('agents.tray.wants_tool', { cli, tool: item.toolName }) : t('agents.tray.wants', { cli });
  const detail = question || menu ? '' : item.toolSummary || (item.source !== 'loom' && answerable && !screen ? item.message : '');
  // La question du CLI (« Run this command? ») sous le titre traduit.
  const meta = !answerable ? t('agents.approval.in_terminal') : screen && !question && !menu ? item.message : '';
  // L'écran du terminal ne sert qu'à comprendre une demande dont Loom n'a pas
  // su extraire l'objet.
  const context = item.source !== 'loom' && (!answerable || (!detail && !menu && !question && item.context))
    ? html`<${TerminalContext} key=${item.id} item=${item} expanded=${expanded && !answerable} />` : null;
  const extra = !answerable && onTerminal && html`<button type="button" class="cv-choice primary" onClick=${onTerminal}>
    <span class="cv-choice-t">${t('agents.approval.open_terminal')}</span></button>`;
  const choices = answerable ? choicesFor(item, run) : [];
  return html`<${Tray} icon=${question ? 'info' : menu ? 'menu' : 'lock'} title=${title} detail=${detail} busy=${busy} vertical=${vertical(item, choices)}
    meta=${meta} context=${context} choices=${choices} extra=${extra} />`;
}

export function SessionApprovals({ session, onTerminal, items }) {
  // Les demandes qui bloquent l'agent et les menus ouverts par une commande /.
  const pending = useStore(agents, s => Object.fromEntries(approvalsFor(session.id, s).filter(a => a.kind !== 'idle').map(item => [item.id, item])));
  const visible = items || Object.values(pending);
  if (!visible.length) return null;
  return html`<section class="cv-approval-stack" aria-label=${t('agents.attention.requests')}>
    ${visible.length > 1 && html`<b class="cv-approval-count">${t('agents.approval.pending_count', { n: visible.length })}</b>`}
    ${visible.map(item => html`<${ApprovalTray} key=${item.id} item=${item} session=${session} onTerminal=${onTerminal} expanded />`)}
  </section>`;
}
