// Bots : la liste et l'état de chaque bot, ses conversations, et l'envoi
// d'un message avec la réponse qui s'écrit. Loom relaie l'API du bot ; la
// clé du bot reste sur le serveur.
import { createStore } from '../../core/lib.js';
import { get, post, request } from '../../core/api.js';
import { visibleRefresh, singleFlight } from '../../core/poll.js';

export const bots = createStore({ loaded: false, list: [], kinds: [], error: '', sessions: {}, overview: {}, adding: false, found: [], installs: [], sync: {} });

export const refreshBots = singleFlight(async () => {
  try {
    const r = await get('/api/bots');
    if (r?.ok) bots.set({ loaded: true, list: r.bots || [], kinds: r.kinds || [], error: '' });
    else bots.set({ loaded: true, error: r?.error || '' });
  } catch (e) { bots.set({ loaded: true, error: e.message }); }
});

const sessionLoads = {};
export function refreshSessions(id) {
  if (!id) return Promise.resolve();
  return (sessionLoads[id] ||= get('/api/bots/' + encodeURIComponent(id) + '/sessions')
    .then(r => { if (r?.ok) bots.set({ sessions: { ...bots.get().sessions, [id]: r.sessions || [] } }); })
    .catch(() => {})
    .finally(() => { delete sessionLoads[id]; }));
}

export async function refreshOverview(id) {
  const r = await get('/api/bots/' + encodeURIComponent(id) + '/overview').catch(e => ({ ok: false, error: e.message }));
  bots.set({ overview: { ...bots.get().overview, [id]: r?.ok ? r.overview : { error: r?.error || 'error' } } });
}

// Bots d'une installation déjà connectée (profils Hermes) pas encore dans Loom.
// Loom cherche les bots sur ses machines (les profils Hermes, par exemple) :
// rien à connecter avant.
export const refreshFound = singleFlight(async (fresh) => {
  const r = await get('/api/bots/discover' + (fresh === true ? '?fresh=1' : ''), { timeout: 60000 }).catch(() => null);
  if (r?.ok) bots.set({ found: r.found || [], installs: r.installs || [] });
});

export async function connectFound(f) {
  const r = await post('/api/bots/connect', { kind: f.kind, machine: f.machine, profile: f.profile }, { timeout: 90000 });
  if (r?.ok) { await refreshBots(); refreshFound(true); }
  return r;
}

// Garde la liste à jour tant que la page est visible ; les bots trouvés sur
// les machines sont relus moins souvent (une commande sur chaque machine).
export const watchBots = () => {
  const a = visibleRefresh(refreshBots, 15000), b = visibleRefresh(refreshFound, 60000);
  return () => { a?.(); b?.(); };
};

export const findBot = id => bots.get().list.find(b => b.id === id);
export const saveBot = body => post('/api/bots/save', body);
export const deleteBot = id => post('/api/bots/delete', { id });
export const addTask = (id, title, body) => post('/api/bots/' + encodeURIComponent(id) + '/tasks', { title, body });
export const runJob = (id, job) => post('/api/bots/' + encodeURIComponent(id) + '/jobs/' + encodeURIComponent(job) + '/run', {});
export const jobAction = (id, job, action) => post('/api/bots/' + encodeURIComponent(id) + '/jobs/' + encodeURIComponent(job) + '/' + action, {});
export const createJob = (id, job) => post('/api/bots/' + encodeURIComponent(id) + '/jobs', job);
// Un tour en cours : répondre à une demande d'accord, ou l'arrêter.
export const runAction = (id, run, action, body = {}) => post('/api/bots/' + encodeURIComponent(id) + '/runs/' + encodeURIComponent(run) + '/' + action, body);

// Les modèles du bot (ceux de ses fournisseurs connectés), lus une fois.
const modelLoads = {};
export function loadModels(id) {
  return (modelLoads[id] ||= get('/api/bots/' + encodeURIComponent(id) + '/models')
    .then(r => r?.ok ? r.models : null).catch(() => null)
    .then(m => { if (!m) delete modelLoads[id]; return m; }));
}

export async function loadMessages(id, sid) {
  const r = await get('/api/bots/' + encodeURIComponent(id) + '/sessions/' + encodeURIComponent(sid) + '/messages');
  if (!r?.ok) throw new Error(r?.error || 'error');
  return r.messages || [];
}

// Envoie un message ; onEvent reçoit delta, tool, tool_done, session, done,
// error. sid « new » ouvre une conversation : l'événement session donne son id.
export async function sendToBot(id, sid, text, onEvent, signal, opts = {}) {
  const r = await request('/api/bots/' + encodeURIComponent(id) + '/sessions/' + encodeURIComponent(sid || 'new') + '/send', {
    method: 'POST', retryAuth: false, timeout: 3600000, signal,
    headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ text, ...opts }),
  });
  if (!r.ok || !r.headers.get('Content-Type')?.includes('text/event-stream')) {
    let msg = 'HTTP ' + r.status;
    try { msg = (await r.json()).error || msg; } catch (_) {}
    throw new Error(msg);
  }
  const reader = r.body.getReader();
  const dec = new TextDecoder();
  let buf = '';
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) return;
      buf += dec.decode(value, { stream: true });
      let i;
      while ((i = buf.indexOf('\n\n')) >= 0) {
        const chunk = buf.slice(0, i); buf = buf.slice(i + 2);
        for (const line of chunk.split('\n')) {
          if (!line.startsWith('data:')) continue;
          try { onEvent(JSON.parse(line.slice(5))); } catch (_) {}
        }
      }
    }
  } finally { reader.releaseLock(); }
}

// Nom d'outil lisible : « mcp__proxmox__list_backups » → « Proxmox · list_backups ».
export function toolLabel(name) {
  const m = /^mcp__([^_]+(?:_[^_]+)*?)__(.+)$/.exec(name || '');
  if (!m) return name || '';
  return m[1].charAt(0).toUpperCase() + m[1].slice(1) + ' · ' + m[2];
}

// Synchro du bot : ses droits sur les outils de Loom, la passerelle écrite
// dans ses réglages MCP, et ce qui est copié sur sa machine.
// La réponse ne porte l'état de la passerelle (link) que quand il est relu.
export const mergeSync = (id, v) => bots.set({ sync: { ...bots.get().sync, [id]: { ...bots.get().sync[id], ...v } } });
const enc = id => '/api/bots/' + encodeURIComponent(id);
export async function loadSync(id, state) {
  const r = await get(enc(id) + '/sync' + (state ? '?state=1' : ''), { timeout: 30000 }).catch(e => ({ ok: false, error: e.message }));
  if (r?.ok) mergeSync(id, r.sync);
  return r;
}
export async function saveSync(id, patch) {
  const r = await post(enc(id) + '/sync', patch);
  if (r?.ok) mergeSync(id, r.sync);
  return r;
}
export const linkLoom = (id, body) => post(enc(id) + '/sync/link', body, { timeout: 90000 });
export const runSync = id => post(enc(id) + '/sync/run', {}, { timeout: 660000 });
export const loadSoul = id => get(enc(id) + '/soul', { timeout: 60000 });
export const saveSoul = (id, text) => post(enc(id) + '/soul', { text }, { timeout: 90000 });

// Les conversations du bot ouvert sont relues souvent : celles qui
// commencent ailleurs (Matrix, une tâche, l'app Hermes) apparaissent seules.
export function watchSessions(id) {
  if (!id) return undefined;
  return visibleRefresh(() => refreshSessions(id), 8000);
}
