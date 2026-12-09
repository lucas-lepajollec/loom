// Début d'une session vide : plutôt que l'écran brut du CLI, les dernières
// conversations du même CLI dans ce dossier, à reprendre d'un clic. La
// session vide laisse sa place à la reprise.
import { t, locale } from '../../core/i18n.js';
import { html, useState, useStore, useEffect } from '../../core/lib.js';
import { toast } from '../../ui/dialog.js';
import { agents, ensureHistory, cliOf } from './store.js';
import { resumeSession, resumeSupport, closeSession } from './actions.js';
import { openSession } from './nav.js';
import { ago } from './rail.js';

const SHOWN = 6;

// Titre lisible : sans les balises d'un texte collé.
export const cleanTitle = text => String(text || '').replace(/<\/?[a-z_]+(?:\s[^>]*)?>/gi, ' ').replace(/\s+/g, ' ').trim();

// live : identifiants des conversations déjà ouvertes dans une session.
export function resumeRows(unified, session, live = new Set()) {
  const dir = String(session.workingDir || '').replace(/\/+$/, '');
  const rows = unified
    .filter(r => r.sessionId !== session.id && !live.has(r.sessionId) && !live.has(r.claudeSessionId) && !live.has(r.resumeId)
      && (r.mode || 'claude') === session.mode
      && String(r.workingDir || '').replace(/\/+$/, '') === dir && resumeSupport(r) !== 'none'
      && cleanTitle(r.title || r.firstPrompt || r.name))
    .sort((a, b) => (b.lastActivityAt || b.createdAt || 0) - (a.lastActivityAt || a.createdAt || 0));
  // « Continuer la plus récente » ne sait reprendre que la dernière.
  return rows.length && resumeSupport(rows[0]) === 'latest' ? rows.slice(0, 1) : rows.slice(0, SHOWN);
}

export function ResumeStart({ session, starting, onTerminal }) {
  const unified = useStore(agents, s => s.unified);
  const sessions = useStore(agents, s => s.sessions);
  const [busy, setBusy] = useState('');
  useEffect(() => { ensureHistory(); }, []);
  const live = new Set();
  for (const s of Object.values(sessions)) for (const k of [s.id, s.claudeSessionId, s.resumeSessionId, s.resumeId]) if (k) live.add(k);
  const rows = resumeRows(unified, session, live);
  const cli = cliOf(session.mode);
  const resume = async r => {
    if (busy) return;
    setBusy(r.sessionId);
    try {
      const next = await resumeSession(r);
      openSession(next);
      closeSession(session.id).catch(() => {});
    } catch (e) { toast(e.message, 'err'); setBusy(''); }
  };
  return html`<div class="cm-start anim-rise">
    <div class="cm-boot-h"><b>${starting ? t('agents.conv.empty_starting', { cli: cli.label }) : t('agents.start.title', { cli: cli.label })}</b>
      <span class="muted">${rows.length ? t('agents.start.text') : t('agents.start.text_empty')}</span></div>
    ${rows.length > 0 && html`<div class="cm-start-list" role="list">
      ${rows.map(r => {
        const at = r.lastActivityAt || r.createdAt;
        const title = cleanTitle(r.title || r.firstPrompt || r.name);
        return html`<button type="button" role="listitem" key=${r.sessionId} class="cm-start-row" disabled=${!!busy} onClick=${() => resume(r)}>
          <span class="trunc">${title}</span>
          ${busy === r.sessionId ? html`<span class="spinner"></span>`
            : at && html`<time datetime=${new Date(at).toISOString()} title=${new Date(at).toLocaleString(locale())}>${ago(at)}</time>`}
        </button>`;
      })}
    </div>`}
    ${onTerminal && html`<button type="button" class="cm-start-term" onClick=${onTerminal}>${t('agents.start.terminal')}</button>`}
  </div>`;
}
