// Le travail d'un tour dans le fil : réflexion, étapes d'outil regroupées,
// plan proposé, compaction du contexte, commandes / et ! de l'utilisateur.
// Les mêmes visuels servent aux trois CLI ; seule la lecture des
// transcriptions change (moteur, agentengine/transcript.go).
import { t } from '../../core/i18n.js';
import { html, useState, cls } from '../../core/lib.js';
import { Icon } from '../../ui/icons.js';
import { md } from '../chat/md.js';
import { Step } from './kit.js';
import { duration, groupWork, groupCounts } from './turns.js';

const GROUP_KEYS = { read: 'conv.g.read', shell: 'conv.g.shell', edit: 'conv.g.edit', search: 'conv.g.search', web: 'conv.g.web', mcp: 'conv.g.mcp',
  agent: 'conv.g.agent', image: 'conv.g.image', plan: 'conv.g.plan', ask: 'conv.g.ask', tool: 'conv.g.tool', status: 'conv.g.status' };
const ICON = { shell: 'terminal', read: 'file', edit: 'edit', search: 'search', web: 'globe', mcp: 'plug', agent: 'agent', image: 'eye', plan: 'compose', ask: 'info', tool: 'tool', status: 'activity' };

const pretty = raw => { try { return JSON.stringify(JSON.parse(raw), null, 2); } catch (_) { return raw; } };
const json = raw => { try { return JSON.parse(raw); } catch (_) { return null; } };
const short = (s, n = 140) => { s = String(s || '').replace(/\s+/g, ' ').trim(); return s.length > n ? s.slice(0, n - 1) + '…' : s; };
const failedOf = tool => tool && (tool.status === 'error' || (Number.isInteger(tool.exitCode) && tool.exitCode !== 0));

export function WorkItems({ items, live }) {
  const groups = groupWork(items);
  return groups.map((x, i) => {
    const tail = live && i === groups.length - 1;
    if (x.k === 'group') return html`<${ToolGroup} key=${i} items=${x.items} live=${tail} />`;
    if (x.k === 'say') return html`<div key=${i} class="cv-say md" dangerouslySetInnerHTML=${{ __html: md(x.text) }}></div>`;
    if (x.k === 'think') return html`<${Thought} key=${i} item=${x} live=${tail} />`;
    if (x.k === 'plan') return html`<${PlanCard} key=${i} text=${x.text} />`;
    if (x.k === 'compact') return html`<div key=${i} class="cv-sep" role="separator"><span>${t('conv.compacted')}</span></div>`;
    return html`<${ToolStep} key=${i} item=${x} />`;
  });
}

// « Lu 3 fichiers · lancé 2 commandes » : se déplie sur chaque étape.
function ToolGroup({ items, live }) {
  const [open, setOpen] = useState(false);
  const counts = groupCounts(items);
  const text = counts.map(([family, n]) => t(GROUP_KEYS[family] || 'conv.g.tool', { n })).join(' · ');
  const failed = items.some(x => failedOf(x.tool));
  return html`<div class=${cls('cv-tool cv-group', open && 'open')}>
    <button type="button" class="cv-step cv-tool-h" aria-expanded=${String(open)} onClick=${() => setOpen(!open)}>
      <${Icon} n=${failed ? 'alert' : ICON[counts[0][0]] || 'tool'} /><span class="cv-step-t">${text.charAt(0).toUpperCase() + text.slice(1)}</span><${Icon} n="right" class="cv-chev" />
    </button>
    ${open ? html`<div class="cv-group-b">${items.map((x, i) => html`<${ToolStep} key=${i} item=${x} />`)}</div>`
      : live && html`<div class="cv-group-b last"><${ToolStep} item=${items[items.length - 1]} /></div>`}
  </div>`;
}

// Réflexion : « Réflexion… » pendant qu'elle s'écrit, puis « A réfléchi 8 s »
// replié ; le texte se déplie.
function Thought({ item, live }) {
  const [open, setOpen] = useState(false);
  const first = item.text.split('\n').map(l => l.trim()).find(Boolean) || '';
  const label = live ? t('conv.thinking_live') : item.ms >= 1000 ? t('conv.thought_for', { time: duration(item.ms) }) : t('conv.thinking');
  return html`<div class=${cls('cv-tool cv-think', open && 'open', live && 'live')}>
    <button type="button" class="cv-step cv-tool-h" aria-expanded=${String(open)} onClick=${() => setOpen(!open)}>
      <${Icon} n="brain" /><span class="cv-step-t"><span class=${live ? 'shimmer-text' : ''}>${label}</span>${!open && html`<span class="cv-think-peek"> · ${first.replace(/[*_#`]/g, '')}</span>`}</span><${Icon} n="right" class="cv-chev" />
    </button>
    ${open && html`<div class="cv-think-b md" dangerouslySetInnerHTML=${{ __html: md(item.text) }}></div>`}
  </div>`;
}

// Plan proposé par l'agent (Claude ExitPlanMode, Codex <proposed_plan>).
export function PlanCard({ text }) {
  const [open, setOpen] = useState(false);
  const long = text.split('\n').length > 14 || text.length > 1400;
  return html`<div class=${cls('cv-plan cv-plan-thread', long && !open && 'clip')}>
    <div class="cv-plan-h"><${Icon} n="compose" /><span>${t('conv.plan')}</span></div>
    <div class="md" dangerouslySetInnerHTML=${{ __html: md(text) }}></div>
    ${long && html`<button type="button" class="cv-plan-more" onClick=${() => setOpen(!open)}>${open ? t('conv.show_less') : t('conv.show_all')}</button>`}
  </div>`;
}

// Libellé d'une étape selon son outil : « $ npm test », « Lu src/app.js »…
function stepView(item) {
  const tool = item.tool || {};
  const sum = tool.summary || item.text.replace(/^[^·]*·\s*/, '');
  const input = json(tool.input) || {};
  switch (item.family) {
    case 'shell': return { mono: true, body: html`<span class="cv-dollar">$</span> <code>${short(tool.summary || input.command || sum, 200)}</code>` };
    case 'read': return { body: html`${t(tool.name === 'List' || /list|ls/i.test(tool.name || '') ? 'conv.s.list' : 'conv.s.read')} <code>${short(sum, 160)}</code>`, plain: true };
    case 'edit': return { body: html`${t('conv.s.edit')} <code>${short(sum, 160)}</code>`, plain: true };
    case 'search': return { body: html`${t('conv.s.search')} <code>${short(input.pattern || input.query || input.Query || sum, 120)}</code>` };
    case 'web': return /fetch|url/i.test(tool.name || '')
      ? { body: html`${t('conv.s.web_fetch')} <span class="cv-url">${short(input.url || input.Url || sum, 120)}</span>` }
      : { body: html`${t('conv.s.web_search')} « ${short(input.query || input.Query || sum, 120)} »` };
    case 'agent': return { body: html`${t('conv.s.agent')} · ${short(input.description || sum, 140)}` };
    case 'image': return { body: html`${t('conv.s.image')} <code>${short(sum, 140)}</code>`, plain: true };
    case 'mcp': {
      const name = String(tool.name || '').replace(/^mcp__/, '').replace(/__/, ' › ').replace('/', ' › ');
      return { body: html`<span class="cv-mcp">${name}</span>${sum && sum !== tool.name ? html` · ${short(sum, 100)}` : ''}` };
    }
    case 'plan': return { body: t('conv.s.plan') };
    case 'ask': {
      const qs = input.questions || [];
      const first = qs[0]?.question || qs[0]?.text || qs[0]?.prompt || sum;
      return { body: html`${t('conv.s.ask')} · ${short(first, 140)}${qs.length > 1 ? html` <span class="cv-meta">+${qs.length - 1}</span>` : ''}` };
    }
    default: return { body: item.text };
  }
}

// Liste de tâches de l'agent (TodoWrite, update_plan) : cases cochées.
function Checklist({ input }) {
  const v = json(input) || {};
  const list = (v.todos || v.plan || v.tasks || []).map(x => ({ text: x.content || x.step || x.subject || x.title || '', status: x.status || '' })).filter(x => x.text);
  if (!list.length) return null;
  return html`<ul class="cv-checklist">${list.map((x, i) => html`<li key=${i} class=${cls(x.status === 'completed' && 'done', x.status === 'in_progress' && 'now')}>
    <span class="cv-box" aria-hidden="true">${x.status === 'completed' && html`<${Icon} n="check" />`}</span><span>${x.text}</span></li>`)}</ul>`;
}

export function ToolStep({ item }) {
  const [open, setOpen] = useState(item.family === 'plan');
  const tool = item.tool;
  if (!tool || (!tool.input && !tool.output)) {
    return html`<${Step} icon=${ICON[item.family] || (item.kind === 'tool' ? 'terminal' : 'activity')} title=${item.full}>${item.text}</${Step}>`;
  }
  const failed = failedOf(tool);
  const view = stepView(item);
  // Lire ou modifier un fichier : le chemin ouvre l'aperçu, rien à déplier.
  if (view.plain) {
    return html`<div class="cv-step" title=${item.full}><${Icon} n=${ICON[item.family]} /><span class="cv-step-t">${view.body}</span></div>`;
  }
  const lines = String(tool.output || '').split('\n');
  return html`<div class=${cls('cv-tool', open && 'open', failed && 'failed')}>
    <button type="button" class="cv-step cv-tool-h" aria-expanded=${String(open)} title=${item.full} onClick=${() => setOpen(!open)}>
      <${Icon} n=${failed ? 'alert' : ICON[item.family] || 'terminal'} /><span class="cv-step-t">${view.body}</span>
      ${failed && Number.isInteger(tool.exitCode) && html`<span class="cv-meta">${t('conv.exit_code', { code: tool.exitCode })}</span>`}
      ${tool.status === 'running' && html`<span class="spinner cv-step-spin"></span>`}
      <${Icon} n="right" class="cv-chev" />
    </button>
    ${open && html`<div class="cv-tool-b">
      ${item.family === 'plan' ? html`<${Checklist} input=${tool.input} />`
        : item.family !== 'shell' && item.family !== 'ask' && tool.input && html`<div class="cv-tool-l">${t('agents.tool.input')}</div><pre class="cv-tool-pre">${pretty(tool.input)}</pre>`}
      ${tool.output && item.family !== 'plan' && html`${item.family !== 'shell' && html`<div class="cv-tool-l">${failed ? t('agents.tool.error') : t('agents.tool.output')}</div>`}
        <pre class=${cls('cv-tool-pre', item.family === 'shell' && 'cv-shell-out')}>${lines.length > 400 ? lines.slice(-400).join('\n') : tool.output}</pre>`}
    </div>`}
  </div>`;
}

// Commande / ou ! lancée par l'utilisateur : la commande à droite, comme une
// demande, puis ce que le CLI a affiché dans une carte à police fixe.
export function CommandTurn({ command }) {
  const [open, setOpen] = useState(false);
  const out = command.output || '';
  const long = out.split('\n').length > 16;
  const shell = command.name === '!';
  // Une sortie dessinée en cadres (Codex /status) garde ses lignes ; une
  // phrase (Claude) revient à la ligne.
  const boxy = shell || /[│┃╭╮╰╯┌┐└┘─]{2}|\s{3,}\S/.test(out);
  return html`<div class="cv-pair cv-cmd">
    <div class="msg-user" data-mark="user"><div class="bubble cv-cmd-bubble">${shell ? html`<span class="cv-dollar">!</span> ${command.args}` : command.text}</div></div>
    ${out ? html`<div class=${cls('cv-cmd-out', boxy && 'boxy', long && !open && 'clip')}>
      <pre>${out}</pre>
      ${long && html`<button type="button" class="cv-plan-more" onClick=${() => setOpen(!open)}>${open ? t('conv.show_less') : t('conv.show_all')}</button>`}
    </div>` : html`<div class="cv-note">${t('conv.cmd_done')}</div>`}
  </div>`;
}
