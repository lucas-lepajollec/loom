// Aperçus épinglés à côté de la conversation, par session et par navigateur.
// L'onglet Aperçu du panneau n'existe que s'il y en a.
import { createStore } from '../../core/lib.js';
import { previewKey } from './deck.js';

const KEY = 'loom.previews.pins.v1';
const LIMIT = 12, SESSIONS = 40;

function load() {
  try {
    const raw = JSON.parse(localStorage.getItem(KEY) || '{}');
    return raw && typeof raw === 'object' && !Array.isArray(raw) ? raw : {};
  } catch (_) { return {}; }
}

export const pins = createStore({ bySession: load() }, { bySession: v => !!v && typeof v === 'object' && !Array.isArray(v) });

const clean = ({ content, attachmentId, explicitTarget, ...item }) => item;
const EMPTY = [];
export const pinsOf = (state, sessionId) => (sessionId && state.bySession[sessionId]) || EMPTY;
export const isPinned = (state, sessionId, item) => pinsOf(state, sessionId).some(p => previewKey(p) === previewKey(item));

function save(bySession) {
  const ids = Object.keys(bySession);
  if (ids.length > SESSIONS) for (const id of ids.slice(0, ids.length - SESSIONS)) delete bySession[id];
  pins.set({ bySession });
  try { localStorage.setItem(KEY, JSON.stringify(bySession)); } catch (_) { /* Gardé en mémoire seulement. */ }
}

export function togglePin(sessionId, item) {
  if (!sessionId || !item) return;
  const all = { ...pins.get().bySession }, cur = all[sessionId] || [];
  const key = previewKey(item);
  const next = cur.some(p => previewKey(p) === key) ? cur.filter(p => previewKey(p) !== key) : [clean(item), ...cur].slice(0, LIMIT);
  delete all[sessionId];
  if (next.length) all[sessionId] = next;
  save(all);
}
