import { extractMentionedFiles } from './panel-helpers.js';
// Conversation d'une session : les blocs que Codeman reconstitue pour chaque
// CLI (prompt, réponses, statuts, outils), rangés en tours avec le kit commun
// (features/conversation). Pour Claude ils viennent de sa transcription JSONL,
// pour Codex de son rollout, pour les autres CLI de la segmentation de
// l'écran. Les fichiers modifiés viennent de l'historique d'édition de
// Codeman, les commandes en cours de ses outils actifs. Rien n'est inventé :
// sans bloc, la vue renvoie au terminal natif.
import { t } from '../../core/i18n.js';
import { html, useState, useEffect, useLayoutEffect, useRef, useMemo, useCallback, useStore, cls } from '../../core/lib.js';
import { Icon } from '../../ui/icons.js';
import { toast } from '../../ui/dialog.js';
import { md } from '../chat/md.js';
import { api, sendPrompt, promptText, keepsLines } from './client.js';
import { useSlash } from './slash.js';
import { agents, stateOf, capsOf, cliOf, pendingFor } from './store.js';
import { agentDraftKey, interrupt } from './actions.js';
import { SessionApprovals } from './approvals.js';
import { AgentTerminal } from './terminal.js';
import { filesOf, hasFiles, quotePath, uploadFiles } from './attach.js';
import { buildTurns, changedFiles, duration } from '../conversation/turns.js';
import { WorkFold, workLabel, Step, Changes, TurnFoot, JumpBottom } from '../conversation/kit.js';
import { Minimap } from '../conversation/minimap.js';
import { previewFromClick } from '../previews/interaction.js';
import { openPreview, openPreviewItem, openPanelTab, notePreviewMentions, collectTurnMentions, normalizeSessionPath } from './panel-state.js';

// Cache LRU par session (stale-while-revalidate) : revenir sur une conversation
// déjà ouverte l'affiche immédiatement sans squelettes, puis la rafraîchit en
// arrière-plan. Borné en nombre de sessions pour garder la mémoire légère.
const CONV_CACHE_MAX = 24;
const convCache = new Map();
// La conversation ouverte survit aussi au rechargement de la page
// (sessionStorage, une seule à la fois, bornée).
const CONV_STORE = 'loom.agents.conv';
function storedConversation(id) {
  try {
    const hit = JSON.parse(sessionStorage.getItem(CONV_STORE) || 'null');
    return hit?.id === id && Array.isArray(hit.blocks) ? { blocks: hit.blocks, edits: hit.edits || [], scrollTop: 0, stick: true } : null;
  } catch (_) { return null; }
}
let storeTimer = 0;
function storeConversation(id, entry) {
  clearTimeout(storeTimer);
  storeTimer = setTimeout(() => {
    try {
      const raw = JSON.stringify({ id, blocks: entry.blocks, edits: entry.edits });
      if (raw.length < 1_500_000) sessionStorage.setItem(CONV_STORE, raw);
    } catch (_) {}
  }, 800);
}
function cacheGet(id) {
  const hit = convCache.get(id) || storedConversation(id);
  if (!hit) return null;
  convCache.delete(id);
  convCache.set(id, hit);
  return hit;
}
function cacheSet(id, patch) {
  const next = { ...(convCache.get(id) || { blocks: null, edits: [], scrollTop: 0, stick: true }), ...patch };
  convCache.delete(id);
  convCache.set(id, next);
  if (next.blocks && (patch.blocks || patch.edits)) storeConversation(id, next);
  while (convCache.size > CONV_CACHE_MAX) convCache.delete(convCache.keys().next().value);
}
export function evictConversationCache(id) {
  if (id) convCache.delete(id);
  else convCache.clear();
  try { if (!id || storedConversation(id)) sessionStorage.removeItem(CONV_STORE); } catch (_) {}
}

function sameBlocks(a, b) {
  if (a === b) return true;
  if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length) return false;
  if (!a.length) return true;
  const i = a.length - 1;
  const x = a[i], y = b[i];
  if (x?.text !== y?.text || x?.role !== y?.role || x?.kind !== y?.kind || x?.timestamp !== y?.timestamp) return false;
  const f1 = a[0], f2 = b[0];
  if (f1?.text !== f2?.text || f1?.timestamp !== f2?.timestamp) return false;
  if (i > 1) {
    const p1 = a[i - 1], p2 = b[i - 1];
    if (p1?.text !== p2?.text || p1?.timestamp !== p2?.timestamp) return false;
  }
  return true;
}

function sameEdits(a, b) {
  if (a === b) return true;
  if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length) return false;
  if (!a.length) return true;
  const i = a.length - 1;
  return a[i]?.id === b[i]?.id && a[0]?.id === b[0]?.id;
}

function sameTools(a, b) {
  if (a === b) return true;
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (a[i]?.id !== b[i]?.id || a[i]?.command !== b[i]?.command || a[i]?.startedAt !== b[i]?.startedAt) return false;
  }
  return true;
}

export function Composer({ session, onTerminal, compact, phone, waiting }) {
  const state = stateOf(session);
  const draftKey = agentDraftKey(session.id);
  const [text, setText] = useState(() => { try { return sessionStorage.getItem(draftKey) || ''; } catch (_) { return ''; } });
  const [sending, setSending] = useState(false);
  const [files, setFiles] = useState([]);
  const [over, setOver] = useState(false);
  const area = useRef(), file = useRef(), inflight = useRef(false), prevId = useRef(session.id);
  const ready = !waiting && (state === 'idle' || state === 'working');
  const cli = cliOf(session.mode);
  useEffect(() => {
    if (prevId.current === session.id) return;
    prevId.current = session.id;
    try { setText(sessionStorage.getItem(draftKey) || ''); } catch (_) { setText(''); }
    setFiles([]);
  }, [session.id]);
  useEffect(() => { try { text ? sessionStorage.setItem(draftKey, text) : sessionStorage.removeItem(draftKey); } catch (_) {} }, [text]);
  useEffect(() => { const a = area.current; if (a) { a.style.height = 'auto'; a.style.height = Math.min(compact || phone ? 140 : Math.round(innerHeight * 0.4), a.scrollHeight) + 'px'; } }, [text, phone]);
  useEffect(() => () => files.forEach(f => f.preview && URL.revokeObjectURL(f.preview)), []);
  // Chaque fichier part tout de suite vers Codeman ; le prompt n'est envoyé
  // qu'une fois tous les chemins connus.
  const add = list => {
    if (!list.length) return;
    const items = list.map(f => ({ key: Math.random().toString(36).slice(2), name: f.name, image: /^image\//.test(f.type), preview: /^image\//.test(f.type) ? URL.createObjectURL(f) : '', path: '', error: '' }));
    setFiles(cur => [...cur, ...items]);
    items.forEach((it, i) => uploadFiles(session.id, [list[i]])
      .then(([path]) => setFiles(cur => cur.map(x => x.key === it.key ? { ...x, path } : x)))
      .catch(e => { toast(e.message, 'err'); setFiles(cur => cur.filter(x => x.key !== it.key)); }));
    area.current?.focus();
  };
  const drop = key => setFiles(cur => { const f = cur.find(x => x.key === key); if (f?.preview) URL.revokeObjectURL(f.preview); return cur.filter(x => x.key !== key); });
  const pending = files.some(f => !f.path);
  const body = () => [files.map(f => quotePath(f.path)).join(' '), text].filter(x => promptText(x)).join(' ');
  const send = async override => {
    const prompt = typeof override === 'string' ? override : body();
    if (inflight.current || !ready || pending || !promptText(prompt)) return;
    inflight.current = true; setSending(true);
    try {
      await sendPrompt(session.id, prompt); setText(''); files.forEach(f => f.preview && URL.revokeObjectURL(f.preview)); setFiles([]);
    } catch (e) { toast(e.code === 'NOT_DELIVERED' ? t('agents.composer.not_delivered') : e.code === 'CONFLICT' ? t('agents.approval.gone') : e.message, 'err'); }
    finally { inflight.current = false; setSending(false); area.current?.focus(); }
  };
  const slash = useSlash({ sessionId: session.id, text, setText, onSend: cmd => send(cmd) });
  const onPaste = e => { const list = filesOf(e.clipboardData); if (list.length && ready) { e.preventDefault(); add(list); } };
  const dnd = {
    onDragOver: e => { if (hasFiles(e) && ready) { e.preventDefault(); e.dataTransfer.dropEffect = 'copy'; setOver(true); } },
    onDragLeave: e => { if (!e.currentTarget.contains(e.relatedTarget)) setOver(false); },
    onDrop: e => { setOver(false); if (!hasFiles(e) || !ready) return; e.preventDefault(); add(filesOf(e.dataTransfer)); },
  };
  const touch = matchMedia('(hover: none)').matches;
  const hint = state === 'starting' ? t('agents.composer.starting') : state === 'stopped' ? t('agents.composer.stopped') : /\n/.test(text) && !keepsLines() ? t('agents.composer.single_line') : '';
  const placeholder = waiting ? t('agents.approval.waiting_before_send')
    : t('agents.composer.placeholder', { cli: phone ? session.name || cli.label : cli.label });
  const model = session.displayModel?.model;
  const canSend = ready && !sending && !pending && !!promptText(body());
  return html`<div class=${cls('composer-wrap cm-composer cv-comp', compact && 'compact', phone && 'phone-composer')} ...${dnd}>
    <div class="cv-stack">
      <${SessionApprovals} session=${session} onTerminal=${onTerminal} />
      ${slash.view}
      <div class=${cls('composer', over && 'drop-on')}>
        ${files.length > 0 && html`<div class="cm-attach">${files.map(f => html`<span key=${f.key} class=${cls('cm-att', !f.path && 'busy')} title=${f.path || f.name}>
          ${f.preview ? html`<img src=${f.preview} alt="" />` : html`<${Icon} n="file" />`}
          <span class="trunc">${f.name}</span>${!f.path && html`<span class="spinner"></span>`}
          <button type="button" class="cm-att-x" aria-label=${t('agents.attach.remove')} onClick=${() => drop(f.key)}><${Icon} n="close" /></button></span>`)}</div>`}
        <input type="file" multiple ref=${file} hidden onChange=${e => { const list = [...(e.target.files || [])]; e.target.value = ''; add(list); }} />
        <textarea ref=${area} rows="1" value=${text} disabled=${!ready && state !== 'starting'}
          aria-label=${t('chat.composer.message')} placeholder=${placeholder}
          onInput=${e => setText(e.target.value)} onPaste=${onPaste}
          onKeyDown=${e => { if (slash.onKeyDown(e)) return; if (e.key === 'Enter' && !e.shiftKey && !touch && !e.isComposing) { e.preventDefault(); send(); } }}></textarea>
        <div class="composer-bar">
          <button type="button" class="icon-btn" aria-label=${t('agents.composer.attach')} title=${t('agents.composer.attach_hint')} disabled=${!ready} onClick=${() => file.current.click()}><${Icon} n="plus" /></button>
          ${model && !phone && html`<span class="cv-chip" title=${t('agents.info.model')}>${model}</span>`}
          ${onTerminal && !phone && html`<button type="button" class="icon-btn" aria-label=${t('agents.view.terminal')} title=${t('agents.view.terminal')} onClick=${onTerminal}><${Icon} n="terminal" /></button>`}
          <span class=${cls('grow composer-hint', hint && 'warn')}>${over ? t('agents.attach.drop') : phone ? '' : hint}</span>
          ${state === 'working' && !canSend ? html`<button type="button" class="send stop" aria-label=${t('agents.composer.interrupt')} title=${t('agents.composer.interrupt_hint')}
              onClick=${() => interrupt(session.id).catch(e => toast(e.message, 'err'))}><${Icon} n="stop" /></button>`
            : html`<button type="button" class="send cm-send" aria-label=${t('agents.composer.send')} disabled=${!canSend} onClick=${send}>${sending ? html`<span class="spinner"></span>` : html`<${Icon} n="arrowUp" />`}</button>`}
        </div>
      </div>
      ${!phone && !compact && html`<div class="cv-hint"><span><kbd>${t('conv.key_enter')}</kbd> ${t('conv.send')}</span><span><kbd>${t('conv.key_shift_enter')}</kbd> ${t('conv.newline')}</span>${state === 'working' && html`<span><kbd>Esc</kbd> ${t('agents.composer.interrupt').toLowerCase()}</span>`}</div>`}
      ${phone && hint && html`<span class="composer-hint warn">${hint}</span>`}
    </div>
  </div>`;
}

// Demande de l'utilisateur : les fichiers joints (chemins déposés par Codeman)
// deviennent des puces ; une interruption est une simple ligne.
const UPLOAD = /(?:^|\s)(\/\S*\.(?:loom|codeman)-uploads\/\S+)/g;
function Prompt({ text }) {
  if (/^\[Request interrupted by user[^\]]*\]$/.test(text.trim())) return html`<div class="cv-note">${t('conv.interrupted')}</div>`;
  const files = [...text.matchAll(UPLOAD)].map(m => m[1]);
  const rest = text.replace(UPLOAD, ' ').trim();
  return html`<div class="msg-user" data-mark="user">
    ${files.length > 0 && html`<div class="cv-atts">${files.map(f => html`<span class="cv-att" title=${f}><${Icon} n="file" />${f.split('/').pop().replace(/^paste-\d+-/, '')}</span>`)}</div>`}
    ${rest && html`<div class="bubble">${rest}</div>`}</div>`;
}

// Lignes de travail d'un tour : ce que l'agent dit en route, ses étapes.
// Une étape d'outil dont le moteur connaît l'entrée ou la sortie se déplie.
const WorkItems = ({ items }) => items.map((x, i) => x.k === 'say'
  ? html`<div key=${i} class="cv-say md" dangerouslySetInnerHTML=${{ __html: md(x.text) }}></div>`
  : x.k === 'think' ? html`<${Thought} key=${i} text=${x.text} />`
  : x.tool && (x.tool.input || x.tool.output) ? html`<${ToolStep} key=${i} item=${x} />`
  : html`<${Step} key=${i} icon=${x.kind === 'tool' ? 'terminal' : 'activity'} title=${x.full}>${x.text}</${Step}>`);

// Réflexion du modèle : une ligne « Réflexion » qui se déplie sur le texte.
function Thought({ text }) {
  const [open, setOpen] = useState(false);
  const first = text.split('\n').map(l => l.trim()).find(Boolean) || '';
  return html`<div class=${cls('cv-tool cv-think', open && 'open')}>
    <button type="button" class="cv-step cv-tool-h" aria-expanded=${String(open)} onClick=${() => setOpen(!open)}>
      <${Icon} n="brain" /><span class="cv-step-t"><span>${t('conv.thinking')}</span>${!open && html`<span class="cv-think-peek"> · ${first.replace(/[*_#`]/g, '')}</span>`}</span><${Icon} n="right" class="cv-chev" />
    </button>
    ${open && html`<div class="cv-think-b md" dangerouslySetInnerHTML=${{ __html: md(text) }}></div>`}
  </div>`;
}

const pretty = raw => { try { return JSON.stringify(JSON.parse(raw), null, 2); } catch (_) { return raw; } };

function ToolStep({ item }) {
  const [open, setOpen] = useState(false);
  const tool = item.tool;
  const failed = tool.status === 'error' || (Number.isInteger(tool.exitCode) && tool.exitCode !== 0);
  return html`<div class=${cls('cv-tool', open && 'open')}>
    <button type="button" class="cv-step cv-tool-h" aria-expanded=${String(open)} title=${item.full} onClick=${() => setOpen(!open)}>
      <${Icon} n=${failed ? 'alert' : 'terminal'} /><span class="cv-step-t">${item.text}</span><${Icon} n="right" class="cv-chev" />
    </button>
    ${open && html`<div class="cv-tool-b">
      ${tool.input && html`<div class="cv-tool-l">${t('agents.tool.input')}</div><pre class="cv-tool-pre">${pretty(tool.input)}</pre>`}
      ${tool.output && html`<div class="cv-tool-l">${failed ? t('agents.tool.error') : t('agents.tool.output')}</div><pre class="cv-tool-pre">${tool.output}</pre>`}
    </div>`}
  </div>`;
}

function Turn({ turn, tools, waiting, loadDiff, model, workingDir, onPreview, onReview }) {
  const changes = useMemo(() => changedFiles(turn.edits), [turn.edits]);
  const answerHtml = useMemo(() => (turn.answer ? md(turn.answer) : ''), [turn.answer]);
  const docs = useMemo(() => extractMentionedFiles([turn], workingDir).slice(0, 4), [turn.answer, turn.items, turn.work, workingDir]);
  if (turn.live) {
    return html`<div class="cv-turn msg-ai" data-mark="ai">
      <${WorkItems} items=${turn.items} />
      ${waiting ? html`<${Step} live>${t('agents.tray.waiting')}</${Step}>`
        : tools.length ? tools.map(x => html`<${Step} key=${x.id || x.command} live since=${x.startedAt}>${t('conv.running')} <code>${x.command}</code></${Step}>`)
        : html`<${Step} live since=${turn.start || Date.now()}>${t('conv.working')}</${Step}>`}
      <${Changes} changes=${changes} loadDiff=${loadDiff} onReview=${onReview} />
    </div>`;
  }
  return html`<div class="cv-turn msg-ai" data-mark="ai">
    ${turn.work.length > 0 && html`<${WorkFold} label=${workLabel(turn.ms)}><${WorkItems} items=${turn.work} /></${WorkFold}>`}
    ${answerHtml && html`<div class="md" dangerouslySetInnerHTML=${{ __html: answerHtml }}></div>`}
    ${docs.length > 0 && html`<div class="cv-docs">${docs.map(p => {
      const name = p.slice(p.lastIndexOf('/') + 1);
      return html`<button type="button" key=${p} class="cv-doc-chip" title=${p} onClick=${() => onPreview(p)}>
        <${Icon} n="file" /><span class="trunc">${name}</span><${Icon} n="eye" class="cv-doc-eye" />
      </button>`;
    })}</div>`}
    <${Changes} changes=${changes} loadDiff=${loadDiff} onReview=${onReview} />
    ${turn.answer && html`<${TurnFoot} parts=${[turn.ms >= 1000 && duration(turn.ms), model]} copy=${turn.answer} />`}
  </div>`;
}

export function Conversation({ session, onTerminal, terminalVisible, compact, phone }) {
  const id = session.id;
  const turnSeq = useStore(agents, s => s.turns[id] || 0);
  const pending = useStore(agents, s => pendingFor(s, id).length);
  const state = stateOf(session);
  const live = state === 'working' || state === 'waiting';
  const initial = cacheGet(id);
  const [blocks, setBlocks] = useState(() => initial?.blocks ?? null);
  const [edits, setEdits] = useState(() => initial?.edits ?? []);
  const [failed, setFailed] = useState('');
  const [tools, setTools] = useState([]);
  const [count, setCount] = useState(30);
  const scroller = useRef();
  const stick = useRef(initial ? initial.stick : true);
  const restoreScroll = useRef(initial && !initial.stick ? initial.scrollTop : -1);
  const seq = useRef(0);
  const inflight = useRef(null);
  const editsInflight = useRef(null);
  const blocksRef = useRef(blocks);
  blocksRef.current = blocks;
  const editsRef = useRef(edits);
  editsRef.current = edits;

  const load = useCallback(async (sync, { force = false } = {}) => {
    // Évite d'empiler des lectures complètes de transcription quand un sondage
    // arrive avant la fin du précédent.
    if (!force && inflight.current) return;
    if (inflight.current) { inflight.current.abort(); inflight.current = null; }
    const ac = new AbortController();
    inflight.current = ac;
    const mine = ++seq.current;
    // L'historique d'édition peut être long à relire : il n'attend pas le fil,
    // et n'est pas lancé en double.
    if (EDIT_MODES.has(session.mode) && (force || !editsInflight.current)) {
      if (editsInflight.current) editsInflight.current.abort();
      const eac = new AbortController();
      editsInflight.current = eac;
      api.edits(id, sync, { signal: eac.signal }).then(e => {
        if (mine !== seq.current || !Array.isArray(e?.entries)) return;
        if (!sameEdits(editsRef.current, e.entries)) {
          setEdits(e.entries);
          cacheSet(id, { edits: e.entries });
        }
      }).catch(() => {}).finally(() => { if (editsInflight.current === eac) editsInflight.current = null; });
    }
    try {
      const r = await api.transcript(id, { signal: ac.signal });
      if (mine !== seq.current) return;
      const next = Array.isArray(r?.messages) ? r.messages : [];
      if (!sameBlocks(blocksRef.current, next)) {
        setBlocks(next);
        cacheSet(id, { blocks: next });
      } else if (blocksRef.current === null) {
        setBlocks(next);
        cacheSet(id, { blocks: next });
      }
      setFailed('');
    } catch (e) {
      if (e?.name === 'AbortError') return;
      if (mine === seq.current && blocksRef.current === null) setFailed(e.message);
    } finally {
      if (inflight.current === ac) inflight.current = null;
    }
  }, [id, session.mode]);

  useEffect(() => {
    const cached = cacheGet(id);
    setBlocks(cached?.blocks ?? null);
    setEdits(cached?.edits ?? []);
    setFailed('');
    setCount(30);
    stick.current = cached ? cached.stick : true;
    restoreScroll.current = cached && !cached.stick ? cached.scrollTop : -1;
    // Avec un cache chaud, l'ouverture est immédiate ; la synchronisation des
    // éditions suit sans bloquer la transcription.
    load(!cached, { force: true });
    api.viewed(id).catch(() => {});
    const onVis = () => { if (!document.hidden) load(false); };
    document.addEventListener('visibilitychange', onVis);
    return () => {
      document.removeEventListener('visibilitychange', onVis);
      const el = scroller.current;
      if (el) cacheSet(id, { scrollTop: el.scrollTop, stick: stick.current });
      if (inflight.current) { inflight.current.abort(); inflight.current = null; }
      if (editsInflight.current) { editsInflight.current.abort(); editsInflight.current = null; }
    };
  }, [id, load]);

  useEffect(() => { if (turnSeq) load(true, { force: true }); }, [turnSeq, load]);

  // Pendant un tour, la transcription grandit sans événement dédié pour la
  // plupart des CLI : relecture régulière tant que la session travaille.
  useEffect(() => {
    if (!live) { setTools(prev => prev.length ? [] : prev); return; }
    let n = 0, alive = true, toolsBusy = false;
    const pollTools = () => {
      if (!TOOL_MODES.has(session.mode) || toolsBusy) return;
      toolsBusy = true;
      api.activeTools(id).then(r => {
        if (!alive) return;
        const next = Array.isArray(r?.tools) ? r.tools.filter(x => x && x.command) : [];
        setTools(prev => sameTools(prev, next) ? prev : next);
      }).catch(() => {}).finally(() => { toolsBusy = false; });
    };
    pollTools();
    const timer = setInterval(() => {
      if (document.hidden) return;
      load(++n % 4 === 0);
      pollTools();
    }, 2500);
    return () => { alive = false; clearInterval(timer); };
  }, [id, live, session.mode, load]);

  useLayoutEffect(() => {
    const el = scroller.current;
    if (!el) return;
    if (restoreScroll.current >= 0) {
      el.scrollTop = restoreScroll.current;
      restoreScroll.current = -1;
      return;
    }
    if (stick.current) el.scrollTop = el.scrollHeight;
  }, [blocks, edits, pending, state, tools.length]);

  const turns = useMemo(() => buildTurns(blocks, edits, live), [blocks, edits, live]);
  // Tout ce que la session a cité, tour par tour : les aperçus suivent chaque
  // nouveau message, les plus anciens passent dans l'historique.
  useEffect(() => { notePreviewMentions(id, collectTurnMentions(turns, session.workingDir)); }, [id, turns, session.workingDir]);
  const onPreview = useCallback(path => openPreview(id, path), [id]);
  const onReview = useCallback(() => openPanelTab('changes'), []);
  const onThreadClick = useCallback(e => {
    const item = previewFromClick(e, session.workingDir);
    if (item?.kind === 'file') { openPreview(id, item.path); return; }
    if (item) { openPreviewItem(id, item); return; }
    const code = e.target.closest('code');
    if (code && !code.closest('pre')) {
      const rel = normalizeSessionPath(code.textContent, session.workingDir);
      if (rel) openPreview(id, rel);
    }
  }, [id, session.workingDir]);
  const hasPrompt = turns.length > 0;
  // Un prompt a été soumis mais Codeman ne sait pas le distinguer à l'écran de
  // ce CLI : l'écran en direct reste la vue fidèle.
  const submitted = !hasPrompt && !!session.lastSubmitAt;
  const cli = cliOf(session.mode);
  const loadDiff = useCallback(async file => {
    const parts = await Promise.all(file.ids.map(e => api.editDiff(id, e)));
    return { text: parts.map(p => p?.diff || '').join('\n'), truncated: parts.some(p => p?.truncated) };
  }, [id]);
  const model = session.displayModel?.model;
  const onScroll = e => {
    const el = e.currentTarget;
    stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
  };
  return html`<div class=${cls('cm-conv', compact && 'compact')}>
    <div class="cv-wrap">
      ${!compact && !phone && html`<${Minimap} scroller=${scroller} />`}
      <div class="thread" ref=${scroller} onScroll=${onScroll}>
        <div class="thread-in up-inline-preview" onClick=${onThreadClick}>
          ${blocks === null && !failed && html`<div class="skeleton" style="height:64px"></div><div class="skeleton" style="height:120px;width:80%"></div>`}
          ${failed && html`<div class="msg-err"><${Icon} n="alert" /><span>${t('agents.conv.unavailable')} — ${failed}</span></div>`}
          ${blocks && !hasPrompt && !terminalVisible && session.mode !== 'shell' && html`<div class=${cls('cm-boot anim-rise', submitted && 'live')}>
            <div class="cm-boot-h"><b>${state === 'starting' ? t('agents.conv.empty_starting', { cli: cli.label }) : submitted ? t('agents.conv.live_title', { cli: cli.label }) : t('agents.conv.boot_title', { cli: cli.label })}</b>
              <span class="muted">${submitted ? t('agents.conv.live_text') : t('agents.conv.boot_text')}</span></div>
            <div class="cm-boot-term"><${AgentTerminal} sessionId=${id} mode=${session.mode} workingDir=${session.workingDir} scrollback=${2000} /></div></div>`}
          ${blocks && !hasPrompt && (terminalVisible || session.mode === 'shell') && html`<div class="cm-conv-empty">
            <p>${t('agents.conv.empty', { cli: cli.label })}</p></div>`}
          ${hasPrompt && capsOf(session.mode).transcript === 'screen' && html`<p class="cm-screen-note muted"><${Icon} n="info" />${t('agents.conv.screen_note')}</p>`}
          ${turns.length > count && html`<button type="button" class="cv-more" onClick=${() => { stick.current = false; setCount(count + 30); }}>${t('conv.earlier', { n: turns.length - count })}</button>`}
          ${turns.slice(-count).map(turn => html`<div key=${turn.key} class="cv-pair">
            <${Prompt} text=${turn.prompt} />
            <${Turn} turn=${turn} tools=${turn.live ? tools : EMPTY_TOOLS} waiting=${turn.live && pending > 0} loadDiff=${loadDiff} model=${model} workingDir=${session.workingDir} onPreview=${onPreview} onReview=${onReview} />
          </div>`)}
        </div>
      </div>
      <${JumpBottom} scroller=${scroller} watch=${turns.length} />
    </div>
    <${Composer} session=${session} compact=${compact} phone=${phone} onTerminal=${onTerminal} waiting=${pending > 0} />
  </div>`;
}
const EMPTY_TOOLS = [];
// Modifications de fichiers et outils en cours que le moteur lit dans la
// transcription de ces CLI.
const EDIT_MODES = new Set(['claude', 'codex']);
const TOOL_MODES = new Set(['claude', 'codex', 'antigravity']);

