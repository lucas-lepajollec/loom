// Aperçus d'une session : au plus OPEN_LIMIT entrées récentes, les plus
// récemment cités d'abord, et un historique qui garde tout le reste de la
// session. Chaque aperçu porte l'heure de sa dernière mention (message,
// modification de fichier, envoi par un agent) : un aperçu de nouveau cité
// revient en tête, même fermé ; les plus anciens passent dans l'historique.
// Ce que l'utilisateur ferme ou rouvre est gardé par navigateur.

export const OPEN_LIMIT = 10;
const KNOWN_LIMIT = 200;
const SAVED_SESSIONS = 40;
const STORE_KEY = 'loom.previews.v1';
const FAVORITE_LIMIT = 30;

export const previewKey = item => JSON.stringify([item.kind, item.target || '', item.port || 0, item.path || '']);

// Ajoute des mentions ({ item, at }) à une table clé → { item, at } en gardant
// la plus récente. Renvoie la même table si rien ne change.
export function mergeMentions(known, list) {
  let next = known;
  for (const m of list || []) {
    if (!m || !m.item) continue;
    const key = previewKey(m.item), cur = next[key], at = Number(m.at) || 0;
    if (cur && cur.at >= at && (!m.item.label || cur.item.label === m.item.label)) continue;
    if (next === known) next = { ...known };
    next[key] = { item: cur && !m.item.label ? cur.item : m.item, at: Math.max(at, cur?.at || 0) };
  }
  const keys = Object.keys(next);
  if (keys.length > KNOWN_LIMIT) {
    const keep = keys.sort((a, b) => next[b].at - next[a].at).slice(0, KNOWN_LIMIT);
    next = Object.fromEntries(keep.map(k => [k, next[k]]));
  }
  return next;
}

// Range les aperçus : `open` pour les entrées récentes, `history` pour le reste, chacun
// avec sa raison (fermé par l'utilisateur ou simplement plus ancien).
export function arrange(mentions, user = {}, active = '', limit = OPEN_LIMIT) {
  const closed = user.closed || {}, touched = user.touched || {};
  const all = new Map();
  for (const [key, m] of Object.entries(mentions || {})) all.set(key, { key, item: m.item, at: m.at });
  for (const [key, t] of Object.entries(touched)) {
    const cur = all.get(key);
    if (!cur) all.set(key, { key, item: t.item, at: t.at });
    else if (t.at > cur.at) all.set(key, { ...cur, at: t.at });
  }
  const ranked = [...all.values()].sort((a, b) => b.at - a.at);
  const open = [], history = [];
  for (const entry of ranked) {
    const shut = closed[entry.key] >= entry.at;
    if (entry.key === active || (!shut && open.length < limit)) open.push(entry);
    else history.push({ ...entry, reason: shut ? 'closed' : 'older' });
  }
  // L'aperçu affiché reste parmi les entrées récentes : il prend la place du plus ancien.
  while (open.length > limit) {
    const i = open.findLastIndex(e => e.key !== active);
    if (i < 0) break;
    history.unshift({ ...open[i], reason: 'older' });
    open.splice(i, 1);
  }
  history.sort((a, b) => b.at - a.at);
  const cleared = user.cleared || 0;
  return { open, history: cleared ? history.filter(e => Math.max(e.at, closed[e.key] || 0) > cleared) : history };
}

// ---- Choix de l'utilisateur, par session, dans ce navigateur ----

function readAll() {
  try {
    const raw = localStorage.getItem(STORE_KEY);
    const data = raw ? JSON.parse(raw) : null;
    return data && typeof data === 'object' && !Array.isArray(data) ? data : {};
  } catch (_) { return {}; }
}

function writeAll(data) {
  try { localStorage.setItem(STORE_KEY, JSON.stringify(data)); } catch (_) { /* Stockage indisponible : la session garde ses choix en mémoire. */ }
}

const trim = (map, n) => Object.fromEntries(Object.entries(map || {})
  .sort((a, b) => (Number(b[1]?.at ?? b[1]) || 0) - (Number(a[1]?.at ?? a[1]) || 0)).slice(0, n));

export function loadUserPrefs(sessionId) {
  const s = sessionId ? readAll()[sessionId] : null;
  return { closed: s?.closed || {}, touched: s?.touched || {}, favorites: s?.favorites || {}, cleared: Number(s?.cleared) || 0 };
}

export function saveUserPrefs(sessionId, prefs) {
  if (!sessionId) return;
  const data = readAll();
  data[sessionId] = { closed: trim(prefs.closed, KNOWN_LIMIT), touched: trim(prefs.touched, KNOWN_LIMIT),
    favorites: trim(prefs.favorites, FAVORITE_LIMIT), cleared: prefs.cleared || 0, at: Date.now() };
  const ids = Object.keys(data);
  if (ids.length > SAVED_SESSIONS) {
    const pinned = id => Number(Object.keys(data[id].favorites || {}).length > 0);
    ids.sort((a, b) => pinned(b) - pinned(a) || (data[b].at || 0) - (data[a].at || 0)).slice(SAVED_SESSIONS).forEach(id => delete data[id]);
  }
  writeAll(data);
}

// Une ouverture explicite compte comme la mention la plus récente.
function metadata({ content, attachmentId, ...item }) { return item; }

export function touchPref(prefs, item, now = Date.now()) {
  const key = previewKey(item);
  const closed = { ...prefs.closed };
  delete closed[key];
  return { ...prefs, closed, touched: { ...prefs.touched, [key]: { item: metadata(item), at: now } } };
}

export function toggleFavorite(prefs, item, now = Date.now()) {
  const key = previewKey(item), favorites = { ...prefs.favorites };
  if (favorites[key]) delete favorites[key];
  else favorites[key] = { item: metadata(item), at: now };
  return { ...prefs, favorites: trim(favorites, FAVORITE_LIMIT) };
}

export function favoriteEntries(mentions, prefs) {
  return Object.entries(prefs.favorites || {}).sort((a, b) => b[1].at - a[1].at)
    .map(([key, value]) => ({ key, item: mentions[key]?.item || value.item, at: value.at }));
}

export function closePref(prefs, key, now = Date.now()) {
  return { ...prefs, closed: { ...prefs.closed, [key]: now } };
}

export function closeAllPref(prefs, keys, now = Date.now()) {
  const closed = { ...prefs.closed };
  for (const key of keys) closed[key] = now;
  return { ...prefs, closed };
}

// Vider l'historique : seuls les aperçus cités ou fermés après restent.
export function clearHistoryPref(prefs, now = Date.now()) {
  return { ...prefs, cleared: now };
}
