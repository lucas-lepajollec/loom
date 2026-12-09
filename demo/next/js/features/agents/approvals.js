import { t } from '../../core/i18n.js';
import { html, useEffect, useRef, useState, useStore, cls } from '../../core/lib.js';
import { toast } from '../../ui/dialog.js';
import { answerLoomApproval } from '../../app/approvals.js';
import { Tray, TrayInput } from '../conversation/kit.js';
import { terminalExcerpt } from '../conversation/turns.js';
import { md } from '../chat/md.js';
import { agents, approvalsFor, capsOf, cliOf } from './store.js';
import { answerApproval } from './actions.js';
import { api } from './client.js';
import { MenuCard } from './menu-card.js';

// Toute demande d'un CLI qui attend l'utilisateur se répond ici, dans la
// conversation et dans « À traiter » : autorisations, questions à une ou
// plusieurs étapes, plans à valider, menus ouverts par une commande /.
// Le moteur tape ensuite les touches que le CLI attend (chiffre, flèches,
// texte), le terminal reste la référence mais n'est jamais nécessaire.

const LOOM_TITLE = {
  'mcp.tool:loom/loom_machine_run': 'agents.tray.loom_run',
  'mcp.tool:agents/start_session': 'agents.tray.loom_session',
};

// Le moteur nomme l'origine d'une demande « origin » (hook, screen,
// artifact) ; Loom pose « source: 'loom' » sur ses propres demandes.
const src = item => item.source || item.origin || '';

function canAnswer(item, session) {
  return src(item) === 'loom' || (!item.answerInTerminal && capsOf(session?.mode).approvals === 'answer');
}

// Le dernier choix d'un dialogue est souvent déjà un refus : pas de doublon.
const DENY_LABEL = /^(no\b|non\b)|\b(cancel|deny|reject|refuser|annuler)\b/i;
// Libellés que Loom donne lui-même (revue de plan d'Antigravity).
const OWN_LABEL = { Approve: 'agents.approval.approve_plan', Reject: 'agents.approval.reject_plan' };
const label = o => OWN_LABEL[o.label] ? t(OWN_LABEL[o.label]) : o.label;

// Raccourcis 1–9 de la première carte affichée, hors champ de saisie.
function useDigits(enabled, onDigit) {
  const cb = useRef(onDigit);
  cb.current = onDigit;
  useEffect(() => {
    if (!enabled || matchMedia('(hover: none)').matches) return;
    const handler = e => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
      if (e.target.closest?.('input, textarea, [contenteditable="true"], [role="dialog"], [role="menu"]')) return;
      const n = Number.parseInt(e.key, 10);
      if (n >= 1 && n <= 9 && cb.current(n)) e.preventDefault();
    };
    document.addEventListener('keydown', handler);
    return () => document.removeEventListener('keydown', handler);
  }, [enabled]);
}

function useRun() {
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const run = async fn => {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    try { await fn(); }
    catch (e) { toast(e.code === 'CONFLICT' ? t('agents.approval.gone') : e.message, 'err'); }
    finally { inFlight.current = false; setBusy(false); }
  };
  return [busy, run];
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

// Questions à une ou plusieurs étapes (Claude AskUserQuestion, Codex
// request_user_input) : une étape à la fois, puis toutes les réponses
// partent ensemble.
function QuestionTray({ item, session, first }) {
  const [busy, run] = useRun();
  const qs = item.questions;
  const [step, setStep] = useState(0);
  const [answers, setAnswers] = useState(() => qs.map(() => ({ options: [], text: '' })));
  const [writing, setWriting] = useState(false);
  const q = qs[step], a = answers[step];
  const last = step === qs.length - 1;
  const submit = next => run(() => answerApproval(item, { action: 'answers', answers: next.map(x => x.text ? { text: x.text } : { options: x.options }) }));
  const commit = patch => {
    const next = answers.map((x, i) => i === step ? { ...x, ...patch } : x);
    setAnswers(next);
    setWriting(false);
    if (last) submit(next); else setStep(step + 1);
  };
  const toggle = n => setAnswers(answers.map((x, i) => i !== step ? x : { text: '', options: x.options.includes(n) ? x.options.filter(y => y !== n) : [...x.options, n].sort() }));
  const choices = q.options.map(o => q.multiSelect
    ? { label: o.label, sub: o.hint, check: true, on: a.options.includes(o.n), hint: String(o.n), run: () => toggle(o.n) }
    : { label: o.label, sub: o.hint, hint: String(o.n), on: a.options[0] === o.n, run: () => commit({ options: [o.n], text: '' }) });
  choices.push({ label: t('agents.approval.other'), quiet: true, run: () => setWriting(true) });
  useDigits(first && !writing, n => {
    const o = q.options[n - 1];
    if (!o || busy) return false;
    if (q.multiSelect) toggle(o.n); else commit({ options: [o.n], text: '' });
    return true;
  });
  const nav = html`<div class="cv-tray-nav">
    ${step > 0 && html`<button type="button" class="cv-choice quiet" disabled=${busy} onClick=${() => { setWriting(false); setStep(step - 1); }}>${t('agents.approval.back')}</button>`}
    <span class="grow"></span>
    <button type="button" class="cv-choice quiet" disabled=${busy} onClick=${() => run(() => answerApproval(item, { action: 'deny' }))}>${t('agents.approval.skip')}</button>
    ${q.multiSelect && html`<button type="button" class="cv-choice primary" disabled=${busy || !a.options.length} onClick=${() => commit({})}>${last ? t('agents.approval.submit') : t('agents.approval.next')}</button>`}
  </div>`;
  const kicker = [qs.length > 1 && t('agents.approval.question_n', { i: step + 1, n: qs.length }), q.header].filter(Boolean).join(' · ');
  return html`<${Tray} icon="info" kicker=${kicker} title=${q.question} busy=${busy} vertical choices=${writing ? [] : choices}
    after=${writing ? html`<${TrayInput} placeholder=${t('agents.approval.other_placeholder')} busy=${busy} onSend=${text => commit({ text, options: [] })} onCancel=${() => setWriting(false)} />` : nav} />`;
}

// Plan à valider : le plan lui-même, puis les choix du CLI. Un choix qui
// demande des précisions ouvre un champ dans la carte.
function PlanTray({ item, session, first }) {
  const [busy, run] = useRun();
  const [writing, setWriting] = useState(null);
  const [open, setOpen] = useState(false);
  const cli = cliOf(session?.mode).label;
  const options = item.options?.length ? item.options : [{ n: 1, label: t('agents.approval.approve_plan') }];
  const answer = (o, text = '') => run(() => answerApproval(item, { action: 'option', option: o.n, text }));
  const choices = options.map((o, i) => ({ label: label(o), sub: o.hint, hint: String(o.n), primary: i === 0,
    run: () => o.text ? setWriting(o) : answer(o) }));
  useDigits(first && !writing, n => { const o = options[n - 1]; if (!o || busy) return false; o.text ? setWriting(o) : answer(o); return true; });
  const plan = item.plan || '';
  // Claude et Codex écrivent le plan dans le fil, juste au-dessus : la carte
  // le garde replié. Le plan d'Antigravity n'existe que dans son fichier.
  const inThread = src(item) !== 'artifact';
  const body = plan && (inThread
    ? html`<details class="cv-plan-peek" open=${open} onToggle=${e => setOpen(e.currentTarget.open)}><summary>${t('agents.approval.see_plan')}</summary>
        <div class="cv-plan"><div class="md" dangerouslySetInnerHTML=${{ __html: md(plan) }}></div></div></details>`
    : html`<div class="cv-plan"><div class="md" dangerouslySetInnerHTML=${{ __html: md(plan) }}></div></div>`);
  const title = src(item) === 'artifact' ? t('agents.tray.plan_review', { cli }) : t('agents.tray.plan', { cli });
  return html`<${Tray} icon="compose" title=${title} meta=${src(item) === 'artifact' ? item.message : ''} context=${body} busy=${busy}
    vertical=${options.length > 2 || options.some(o => o.hint)} choices=${writing ? [] : choices}
    after=${writing && html`<${TrayInput} placeholder=${t('agents.approval.change_placeholder')} busy=${busy} optional=${src(item) === 'artifact'}
      onSend=${text => answer(writing, text)} onCancel=${() => setWriting(null)} />`} />`;
}

// Autorisations et menus : les choix du CLI tels qu'il les propose ; une
// option qui attend du texte ouvre un champ ; un menu peut ne valoir que
// pour cette session.
function ChoiceTray({ item, session, onTerminal, expanded, first }) {
  const [busy, run] = useRun();
  const [writing, setWriting] = useState(null);
  const [sessionOnly, setSessionOnly] = useState(true);
  const cli = cliOf(session?.mode).label;
  const answerable = canAnswer(item, session);
  const question = item.kind === 'question', menu = item.kind === 'menu';
  const screen = src(item) === 'screen';
  const scope = item.sessionScope && sessionOnly ? 'session' : '';
  const pick = (o, text = '') => run(() => answerApproval(item, { action: 'option', option: o.n, text, scope }));
  const options = item.options?.length ? item.options : [{ n: 1, label: t('agents.approval.approve') }];
  useDigits(first && !writing && answerable && src(item) !== 'loom', n => {
    const o = item.options?.find(x => x.n === n);
    if (!o || busy) return false;
    o.text ? setWriting(o) : pick(o);
    return true;
  });
  let choices = [];
  if (answerable && src(item) === 'loom') choices = [
    { label: t('approvals.allow'), primary: true, run: () => run(() => answerLoomApproval(item.policy, 'allow_once')) },
    { label: t('approvals.deny'), deny: true, run: () => run(() => answerLoomApproval(item.policy, 'deny')) },
  ];
  else if (answerable) {
    const numbered = options.length > 2 || options.some(o => o.hint || o.label.length > 28);
    choices = options.map((o, index) => ({ label: label(o), sub: o.hint, hint: numbered && o.n <= 9 ? String(o.n) : '',
      primary: index === 0 && item.kind === 'permission', deny: DENY_LABEL.test(o.label) && index === options.length - 1,
      check: o.multi, on: o.checked,
      run: () => o.text ? setWriting(o) : item.options?.length ? pick(o) : run(() => answerApproval(item, { action: 'approve' })) }));
    const lastOption = options[options.length - 1];
    if (menu) choices.push({ label: t('agents.approval.close'), quiet: true, run: () => run(() => answerApproval(item, { action: 'deny' })) });
    else if (!question && !DENY_LABEL.test(lastOption.label)) choices.push({ label: t('agents.approval.deny'), deny: true,
      run: () => run(() => answerApproval(item, { action: 'deny' })) });
  }
  // « Question 1/2: Which color? » (Antigravity) : le rang passe au-dessus.
  const numbered = question && /^Question (\d+)\/(\d+):\s*(.+)$/.exec(item.message || '');
  const title = numbered ? numbered[3] : question ? (item.message || item.toolSummary || t('agents.tray.question', { cli }))
    : menu ? (item.message || t('agents.tray.menu', { cli }))
    : src(item) === 'loom' ? LOOM_TITLE[item.policy?.subject] ? t(LOOM_TITLE[item.policy.subject], { cli }) : item.message
    : item.toolName ? t('agents.tray.wants_tool', { cli, tool: item.toolName }) : t('agents.tray.wants', { cli });
  const detail = question || menu ? '' : item.toolSummary || (src(item) !== 'loom' && answerable && !screen ? item.message : '');
  // La question du CLI (« Run this command? ») sous le titre traduit.
  const meta = !answerable ? t('agents.approval.in_terminal') : screen && !question && !menu ? item.message : '';
  // L'écran du terminal ne sert qu'à comprendre une demande dont Loom n'a pas
  // su extraire l'objet.
  const context = src(item) !== 'loom' && (!answerable || (!detail && !menu && !question && item.context))
    ? html`<${TerminalContext} key=${item.id} item=${item} expanded=${expanded && !answerable} />` : null;
  const extra = !answerable && onTerminal && html`<button type="button" class="cv-choice primary" onClick=${onTerminal}>
    <span class="cv-choice-t">${t('agents.approval.open_terminal')}</span></button>`;
  const vertical = question || menu || choices.length > 3 || choices.some(c => c.sub || c.label.length > 28);
  const scopeRow = item.sessionScope && answerable && !writing && html`<label class="cv-tray-scope">
    <input type="checkbox" checked=${sessionOnly} onChange=${e => setSessionOnly(e.currentTarget.checked)} />
    <span>${t('agents.approval.session_only')}</span></label>`;
  return html`<${Tray} icon=${question ? 'info' : menu ? 'menu' : 'lock'} title=${title} detail=${detail} busy=${busy} vertical=${vertical}
    kicker=${numbered && numbered[2] !== '1' ? t('agents.approval.question_n', { i: numbered[1], n: numbered[2] }) : ''}
    meta=${meta} context=${context} choices=${writing ? [] : choices} extra=${extra}
    after=${writing ? html`<${TrayInput} placeholder=${t('agents.approval.other_placeholder')} busy=${busy} onSend=${text => pick(writing, text)} onCancel=${() => setWriting(null)} />` : scopeRow} />`;
}

export function ApprovalTray({ item, session, onTerminal, expanded = false, first = false }) {
  if (item.kind === 'menu' && canAnswer(item, session)) return html`<${MenuCard} key=${item.id} item=${item} session=${session} first=${first} />`;
  if (item.questions?.length && canAnswer(item, session)) return html`<${QuestionTray} key=${item.id} item=${item} session=${session} first=${first} />`;
  if (item.kind === 'plan' && canAnswer(item, session)) return html`<${PlanTray} key=${item.id} item=${item} session=${session} first=${first} />`;
  return html`<${ChoiceTray} key=${item.id} item=${item} session=${session} onTerminal=${onTerminal} expanded=${expanded} first=${first} />`;
}

export function SessionApprovals({ session, onTerminal, items }) {
  // Les demandes qui bloquent l'agent et les menus ouverts par une commande /.
  const pending = useStore(agents, s => Object.fromEntries(approvalsFor(session.id, s).filter(a => a.kind !== 'idle').map(item => [item.id, item])));
  const visible = items || Object.values(pending);
  if (!visible.length) return null;
  return html`<section class="cv-approval-stack" aria-label=${t('agents.attention.requests')}>
    ${visible.length > 1 && html`<b class="cv-approval-count">${t('agents.approval.pending_count', { n: visible.length })}</b>`}
    ${visible.map((item, i) => html`<${ApprovalTray} key=${item.id} item=${item} session=${session} onTerminal=${onTerminal} expanded first=${!items && i === 0} />`)}
  </section>`;
}
