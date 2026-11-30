// État partagé du panneau latéral d'agent : onglet actif, largeur
// redimensionnable persistée, fichiers ouverts en aperçu et documents cités
// par l'agent dans le fil de conversation.
import { createStore } from '../../core/lib.js';
import {
  DEFAULT_PANEL_WIDTH, MIN_PANEL_WIDTH, MAX_PANEL_WIDTH,
  clampPanelWidth, isMarkdownPath, normalizeSessionPath,
  extractMentionedFiles, extractFilesFromText, extractOsc8Uris, findFileLinksInLine,
  collectTurnMentions,
} from './panel-helpers.js';
import { mergeMentions, previewKey } from '../previews/deck.js';

export {
  DEFAULT_PANEL_WIDTH, MIN_PANEL_WIDTH, MAX_PANEL_WIDTH,
  clampPanelWidth, isMarkdownPath, normalizeSessionPath,
  extractMentionedFiles, extractFilesFromText, extractOsc8Uris, findFileLinksInLine,
  collectTurnMentions,
};

const WIDTH_KEY = 'loom.codeman.inspWidth';

function loadWidth() {
  try {
    const raw = localStorage.getItem(WIDTH_KEY);
    if (!raw) return DEFAULT_PANEL_WIDTH;
    return clampPanelWidth(Number(raw));
  } catch (_) {
    return DEFAULT_PANEL_WIDTH;
  }
}

export function setLivePanelWidth(w) {
  const clamped = clampPanelWidth(w);
  if (panelState.get().width !== clamped) panelState.set({ width: clamped });
  return clamped;
}

export function savePanelWidth(w) {
  const clamped = clampPanelWidth(w);
  panelState.set({ width: clamped });
  try { localStorage.setItem(WIDTH_KEY, String(clamped)); } catch (_) {}
  return clamped;
}

export const panelState = createStore({
  tab: 'session',
  width: loadWidth(),
  // Par sessionId : { active, recent, detected (fichiers cités, du plus récent), mentions }
  previews: {},
  // Incrémenté quand la conversation demande d'ouvrir le panneau sur un aperçu.
  openRequest: 0,
}, {
  previews: v => !!v && typeof v === 'object' && !Array.isArray(v),
});

export function previewFor(state, sessionId) {
  return (state.previews && sessionId && state.previews[sessionId]) || EMPTY_PREVIEW;
}
const EMPTY_PREVIEW = { active: '', recent: [], detected: [], mentions: {} };

export function setPanelTab(tab) {
  if (panelState.get().tab !== tab) panelState.set({ tab });
}

export function openPanelTab(tab) {
  const st = panelState.get();
  panelState.set({ tab, openRequest: st.openRequest + 1 });
}

export function openPreview(sessionId, rawPath, { openPanel = true } = {}) {
  if (!sessionId || !rawPath) return;
  const path = String(rawPath).trim();
  if (!path) return;
  const st = panelState.get();
  const cur = st.previews[sessionId] || EMPTY_PREVIEW;
  const recent = [path, ...cur.recent.filter(p => p !== path)].slice(0, 12);
  const next = { ...st.previews, [sessionId]: { ...cur, active: path, recent, request: null } };
  const width = st.width < 460 ? clampPanelWidth(480) : st.width;
  if (width !== st.width) {
    try { localStorage.setItem(WIDTH_KEY, String(width)); } catch (_) {}
  }
  panelState.set({
    tab: 'preview',
    width,
    previews: next,
    ...(openPanel ? { openRequest: st.openRequest + 1 } : {}),
  });
}

export function openPreviewItem(sessionId, item) {
  if (!sessionId || !item) return;
  const st = panelState.get();
  const cur = previewFor(st, sessionId);
  const seq = st.openRequest + 1;
  panelState.set({ tab: 'preview', openRequest: seq,
    previews: { ...st.previews, [sessionId]: { ...cur, request: { item, seq } } } });
}

export function closePreview(sessionId) {
  const st = panelState.get();
  const cur = st.previews[sessionId];
  const next = cur ? { ...st.previews, [sessionId]: { ...cur, active: '', request: null } } : st.previews;
  panelState.set({
    tab: st.tab === 'preview' ? 'session' : st.tab,
    previews: next,
  });
}

// Mentions ({ item, at }) relevées dans la session : elles rangent les
// aperçus du plus récent au plus ancien (voir previews/deck.js). Les fichiers
// cités restent listés à part pour l'onglet Session.
export function notePreviewMentions(sessionId, list, { onlyNew = false } = {}) {
  if (!sessionId || !Array.isArray(list) || !list.length) return;
  const st = panelState.get();
  const cur = st.previews[sessionId] || EMPTY_PREVIEW;
  const known = cur.mentions || {};
  const fresh = onlyNew ? list.filter(m => m && m.item && !known[previewKey(m.item)]) : list;
  const mentions = mergeMentions(known, fresh);
  if (mentions === known) return;
  const detected = Object.values(mentions).filter(m => m.item.kind === 'file')
    .sort((a, b) => b.at - a.at).map(m => m.item.path).slice(0, 40);
  panelState.set({
    previews: { ...st.previews, [sessionId]: { ...cur, mentions, detected } },
  });
}

// Fichiers repérés dans le terminal d'un CLI : relus en boucle, ils ne
// comptent comme nouvelle mention que la première fois.
export function mergeDetectedDocs(sessionId, paths) {
  if (!Array.isArray(paths)) return;
  const now = Date.now();
  notePreviewMentions(sessionId, paths.filter(Boolean).map(path => ({ item: { kind: 'file', path }, at: now })), { onlyNew: true });
}

export function mergePreviewUrls(sessionId, urls) {
  if (!Array.isArray(urls)) return;
  const now = Date.now();
  const list = [];
  for (const href of urls) {
    try {
      const u = new URL(href);
      list.push({ item: { kind: 'port', port: Number(u.port), path: u.pathname + u.search + u.hash }, at: now });
    } catch (_) { /* URL invalide ignorée. */ }
  }
  notePreviewMentions(sessionId, list, { onlyNew: true });
}
