// Menu « / » du composer : les commandes du CLI de la session (intégrées,
// personnalisées du projet et de l'utilisateur, skills), lues par le moteur.
// Choisir une commande l'écrit dans le composer ; une commande sans argument
// part avec Entrée. Rien n'est envoyé au CLI pour la découvrir.
import { t } from '../../core/i18n.js';
import { html, useState, useEffect, useRef, cls } from '../../core/lib.js';
import { api } from './client.js';

const cache = new Map();
export function loadCommands(sessionId) {
  if (!cache.has(sessionId)) {
    cache.set(sessionId, api.commands(sessionId).then(r => r?.commands || []).catch(() => { cache.delete(sessionId); return []; }));
  }
  return cache.get(sessionId);
}

// Commandes qui correspondent au premier mot tapé (« /mo » → /model…).
export function matchCommands(list, text) {
  const m = /^\/(\S*)$/.exec(text || '');
  if (!m) return null;
  const q = m[1].toLowerCase();
  const name = c => c.name.replace(/^[/$]/, '').toLowerCase();
  const hits = (list || []).filter(c => !q || name(c).includes(q));
  hits.sort((a, b) => (name(b).startsWith(q) ? 1 : 0) - (name(a).startsWith(q) ? 1 : 0));
  return hits.slice(0, 60);
}

const GROUP = { builtin: 'agents.slash.builtin', custom: 'agents.slash.custom', skill: 'agents.slash.skill' };

// Hook du composer : ouvre la liste, suit la sélection et intercepte les
// touches. Renvoie le rendu et le gestionnaire de clavier.
export function useSlash({ sessionId, text, setText, onSend }) {
  const [list, setList] = useState(null);
  const [index, setIndex] = useState(0);
  const [closed, setClosed] = useState('');
  useEffect(() => { setList(null); }, [sessionId]);
  useEffect(() => {
    if (list === null && /^\/\S*$/.test(text || '')) loadCommands(sessionId).then(setList);
  }, [text, sessionId, list]);
  const items = closed === text ? null : matchCommands(list, text);
  const open = !!items && list !== null;
  useEffect(() => { setIndex(0); }, [text]);
  const pick = (c, send) => {
    if (send && c.mode === 'send' && !c.args) { setText(''); onSend(c.name); return; }
    setText(c.name + ' ');
    setClosed(c.name + ' ');
  };
  const onKeyDown = e => {
    if (!open || !items.length) return false;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const n = items.length;
      setIndex(i => (i + (e.key === 'ArrowDown' ? 1 : n - 1)) % n);
      return true;
    }
    if (e.key === 'Tab' || (e.key === 'Enter' && !e.shiftKey && !e.isComposing)) {
      e.preventDefault();
      pick(items[Math.min(index, items.length - 1)], e.key === 'Enter');
      return true;
    }
    if (e.key === 'Escape') { e.preventDefault(); setClosed(text); return true; }
    return false;
  };
  const view = open ? html`<div class="cm-slash pop" role="listbox" aria-label=${t('agents.slash.title')}>
    ${items.length ? items.map((c, i) => {
      const head = i === 0 || items[i - 1].group !== c.group;
      return html`${head && html`<div class="cm-slash-h" role="presentation">${t(GROUP[c.group] || GROUP.builtin)}</div>`}
        <button type="button" role="option" key=${c.name} aria-selected=${String(i === index)} class=${cls('item cm-slash-i', i === index && 'on')}
          onMouseDown=${e => e.preventDefault()} onMouseEnter=${() => setIndex(i)} onClick=${() => pick(c, false)}>
          <span class="mono cm-slash-n">${c.name}${c.args && html` <small>${c.args}</small>`}</span>
          <span class="cm-slash-d trunc">${c.description || ''}</span>
        </button>`;
    }) : html`<span class="cm-slash-none">${t('agents.slash.empty')}</span>`}
  </div>` : null;
  return { view, onKeyDown, open };
}
