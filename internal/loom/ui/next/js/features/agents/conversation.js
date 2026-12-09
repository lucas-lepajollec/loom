import { turnPreviewItems } from './panel-helpers.js';
// Conversation d'une session : les blocs que Codeman reconstitue pour chaque
// CLI (prompt, réponses, statuts, outils), rangés en tours avec le kit commun
// (features/conversation). Pour Claude ils viennent de sa transcription JSONL,
// pour Codex de son rollout, pour les autres CLI de la segmentation de
// l'écran. Les fichiers modifiés viennent de l'historique d'édition de
// Codeman, les commandes en cours de ses outils actifs. Rien n'est inventé :
// sans bloc, la vue renvoie au terminal natif.
import { t } from '../../core/i18n.js';
import { html, useState, useEffect, useLayoutEffect, useRef, useMemo, useCallback, useStore, createStore, cls } from '../../core/lib.js';
import { useThreadScroll, useDockHeight } from '../conversation/scroll.js';
import { BackgroundTasks } from '../conversation/background.js';
import { ResumeStart } from './resume-start.js';
import { Icon } from '../../ui/icons.js';
import { confirm, toast } from '../../ui/dialog.js';
import { md } from '../chat/md.js';
import { api, sendPrompt, promptText, keepsLines } from './client.js';
import { useSlash } from './slash.js';
import { agents, stateOf, capsOf, cliOf, pendingFor, approvalsFor } from './store.js';
import { agentDraftKey, interrupt } from './actions.js';
import { SessionApprovals } from './approvals.js';
import { AgentTerminal } from './terminal.js';
import { filesOf, hasFiles, quotePath, uploadFiles, sessionFileURL } from './attach.js';
import { openImages, IMAGE_EXT, Thumb } from '../../ui/lightbox.js';
import { openViewer } from '../previews/viewer.js';
import { pins, pinsOf, togglePin } from '../previews/pins.js';
import { previewKey } from '../previews/deck.js';
import { matchRenderer } from '../previews/renderers.js';
import { itemTitle, useShownItems, prepareItem } from '../previews/open.js';
import { previewFileURL } from '../previews/navigation.js';
import { buildTurns, changedFiles, duration } from '../conversation/turns.js';
import { WorkFold, workLabel, Step, Changes, TurnFoot, JumpBottom } from '../conversation/kit.js';
import { WorkItems, CommandTurn } from '../conversation/work.js';
import { ControlsBar, supportsControls } from './controls.js';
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

// Demandes envoyées que la transcription n'a pas encore : elles s'affichent
// tout de suite, puis laissent la place au message lu chez le CLI.
const sentPrompts = createStore({ byId: {} });
const setSent = (id, value) => sentPrompts.set(s => ({ byId: { ...s.byId, [id]: value } }));
const flat = text => String(text || '').replace(/\s+/g, ' ').trim();
export function promptArrived(turns, sent) {
  const want = flat(sent.text).slice(0, 120);
  return !!want && turns.slice(-3).some(turn => {
    const got = flat(turn.prompt);
    return got && (got.startsWith(want) || want.startsWith(got.slice(0, 120)));
  });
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

// Les pièces jointes en attente d'envoi, par session : elles restent quand on
// change de page, et un envoi de fichier en cours se termine même si la
// conversation n'est plus affichée. Celles déjà envoyées à la machine sont
// aussi gardées pour l'onglet (sessionStorage), sans leur aperçu.
const attachDrafts = createStore({ bySession: {} });
const attachKey = id => agentDraftKey(id) + '.files';
function storedAttachments(id) {
  try { return (JSON.parse(sessionStorage.getItem(attachKey(id)) || '[]') || []).filter(f => f?.path && f.key); } catch (_) { return []; }
}
function attachmentsOf(id) {
  const all = attachDrafts.get().bySession;
  return id in all ? all[id] : storedAttachments(id);
}
function setAttachments(id, fn) {
  const next = fn(attachmentsOf(id));
  attachDrafts.set(s => ({ bySession: { ...s.bySession, [id]: next } }));
  try {
    const kept = next.filter(f => f.path).map(({ key, name, image, path }) => ({ key, name, image, path }));
    kept.length ? sessionStorage.setItem(attachKey(id), JSON.stringify(kept)) : sessionStorage.removeItem(attachKey(id));
  } catch (_) {}
}

// Aperçu d'une pièce jointe image : l'aperçu local tant qu'il existe, puis le
// fichier déposé dans la session (après un rechargement de la page).
const imageOf = (f, sid) => f.preview || (f.path && (f.image || IMAGE_EXT.test(f.path)) ? sessionFileURL(sid, f.path) : '');
function showImages(files, f, sid) {
  const list = files.map(x => ({ key: x.key, name: x.name, src: imageOf(x, sid) })).filter(x => x.src);
  openImages(list, list.findIndex(x => x.key === f.key));
}

export function Composer({ session, onTerminal, compact, phone, waiting }) {
  const state = stateOf(session);
  // Un menu ouvert dans le CLI prend ses touches : les réglages attendent.
  const menuOpen = useStore(agents, a => approvalsFor(session.id, a).some(x => x.kind === 'menu'));
  const draftKey = agentDraftKey(session.id);
  const [text, setText] = useState(() => { try { return sessionStorage.getItem(draftKey) || ''; } catch (_) { return ''; } });
  const [sending, setSending] = useState(false);
  const files = useStore(attachDrafts, a => a.bySession[session.id] ?? null) ?? attachmentsOf(session.id);
  const sid = session.id;
  const setFiles = fn => setAttachments(sid, typeof fn === 'function' ? fn : () => fn);
  const [over, setOver] = useState(false);
  const area = useRef(), file = useRef(), inflight = useRef(false), prevId = useRef(session.id), aside = useRef('');
  const ready = !waiting && (state === 'idle' || state === 'working');
  const cli = cliOf(session.mode);
  useEffect(() => {
    if (prevId.current === session.id) return;
    prevId.current = session.id;
    try { setText(sessionStorage.getItem(draftKey) || ''); } catch (_) { setText(''); }
  }, [session.id]);
  useEffect(() => { try { text ? sessionStorage.setItem(draftKey, text) : sessionStorage.removeItem(draftKey); } catch (_) {} }, [text]);
  useEffect(() => { const a = area.current; if (a) { a.style.height = 'auto'; a.style.height = Math.min(compact || phone ? 140 : Math.round(innerHeight * 0.4), a.scrollHeight) + 'px'; } }, [text, phone]);
  // Chaque fichier part tout de suite vers Codeman ; le prompt n'est envoyé
  // qu'une fois tous les chemins connus.
  const add = list => {
    if (!list.length) return;
    const items = list.map(f => ({ key: Math.random().toString(36).slice(2), name: f.name, image: /^image\//.test(f.type), preview: /^image\//.test(f.type) ? URL.createObjectURL(f) : '', path: '', error: '' }));
    setFiles(cur => [...cur, ...items]);
    items.forEach((it, i) => uploadFiles(sid, [list[i]])
      .then(([path]) => setAttachments(sid, cur => cur.map(x => x.key === it.key ? { ...x, path } : x)))
      .catch(e => { toast(e.message, 'err'); setAttachments(sid, cur => cur.filter(x => x.key !== it.key)); }));
    area.current?.focus();
  };
  const drop = key => setFiles(cur => { const f = cur.find(x => x.key === key); if (f?.preview) URL.revokeObjectURL(f.preview); return cur.filter(x => x.key !== key); });
  const pending = files.some(f => !f.path);
  const body = () => [files.map(f => quotePath(f.path)).join(' '), text].filter(x => promptText(x)).join(' ');
  const send = async override => {
    const prompt = typeof override === 'string' ? override : body();
    if (inflight.current || !ready || pending || !promptText(prompt)) return;
    inflight.current = true; setSending(true);
    if (session.mode === 'pi' && prompt.trim() === '/share' &&
        !await confirm(t('agents.slash.share_title'), t('agents.slash.share_text'), { ok: t('agents.slash.share_confirm') })) {
      inflight.current = false; setSending(false); return;
    }
    const draft = typeof override === 'string' ? '' : text;
    setSent(session.id, { text: prompt, at: Date.now() });
    setText('');
    try {
      await sendPrompt(session.id, prompt); files.forEach(f => f.preview && URL.revokeObjectURL(f.preview)); setFiles([]);
    } catch (e) { setSent(session.id, null); if (draft) setText(draft); toast(e.code === 'NOT_DELIVERED' ? t('agents.composer.not_delivered') : e.code === 'CONFLICT' ? t('agents.approval.gone') : e.message, 'err'); }
    finally { inflight.current = false; setSending(false); area.current?.focus(); }
  };
  const slash = useSlash({ session, text, setText, onSend: cmd => send(cmd), working: state === 'working', menuOpen });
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
  const controls = supportsControls(session) && session.pid
    ? { session, phone, disabled: state === 'stopped', waiting: waiting || menuOpen, working: state === 'working' } : null;
  // Le menu / s'ouvre aussi à la souris : un « / » dans un champ vide, que
  // le même bouton retire pour refermer la liste.
  // Un brouillon en cours est mis de côté le temps de la liste.
  const openCommands = () => {
    if (slash.open && /^\/\S*$/.test(text)) { setText(aside.current); aside.current = ''; }
    else { aside.current = /^\//.test(text) ? '' : text; setText('/'); }
    area.current?.focus();
  };
  return html`<div class=${cls('composer-wrap cm-composer cv-comp', compact && 'compact', phone && 'phone-composer')} ...${dnd}>
    <div class="cv-stack">
      <${SessionApprovals} session=${session} onTerminal=${onTerminal} />
      <${BackgroundTasks} sessionId=${session.id} live=${state === 'working' || state === 'waiting'} />
      ${slash.view}
      <div class=${cls('composer', over && 'drop-on')}>
        ${files.length > 0 && html`<div class="cm-attach">${files.map(f => html`<span key=${f.key} class=${cls('cm-att', !f.path && 'busy')} title=${f.path || f.name}>
          ${imageOf(f, sid) ? html`<button type="button" class="cm-att-img" aria-label=${t('lightbox.open', { name: f.name })} onClick=${() => showImages(files, f, sid)}><img src=${imageOf(f, sid)} alt="" /></button>` : html`<${Icon} n="file" />`}
          <span class="trunc">${f.name}</span>${!f.path && html`<span class="spinner"></span>`}
          <button type="button" class="cm-att-x" aria-label=${t('agents.attach.remove')} onClick=${() => drop(f.key)}><${Icon} n="close" /></button></span>`)}</div>`}
        <input type="file" multiple ref=${file} hidden onChange=${e => { const list = [...(e.target.files || [])]; e.target.value = ''; add(list); }} />
        <textarea ref=${area} rows="1" value=${text} disabled=${!ready && state !== 'starting'}
          aria-label=${t('chat.composer.message')} placeholder=${placeholder}
          onInput=${e => setText(e.target.value)} onPaste=${onPaste}
          onKeyDown=${e => { if (slash.onKeyDown(e)) return; if (e.key === 'Enter' && !e.shiftKey && !touch && !e.isComposing) { e.preventDefault(); send(); } }}></textarea>
        <div class="composer-bar">
          <button type="button" class="icon-btn" aria-label=${t('agents.composer.attach')} title=${t('agents.composer.attach_hint')} disabled=${!ready} onClick=${() => file.current.click()}><${Icon} n="plus" /></button>
          <button type="button" class=${cls('icon-btn', slash.open && 'on')} aria-label=${t('agents.composer.commands')} title=${t('agents.composer.commands_hint')} aria-expanded=${String(!!slash.open)}
            disabled=${!ready && state !== 'starting'} onClick=${openCommands}><${Icon} n="slash" /></button>
          ${onTerminal && !phone && html`<button type="button" class="icon-btn" aria-label=${t('agents.view.terminal')} title=${t('agents.view.terminal')} onClick=${onTerminal}><${Icon} n="terminal" /></button>`}
          ${controls && !phone && html`<${ControlsBar} part="mode" ...${controls} />`}
          <span class=${cls('grow composer-hint', hint && 'warn')}>${over ? t('agents.attach.drop') : phone ? '' : hint}</span>
          ${controls ? html`<${ControlsBar} part="model" ...${controls} />`
            : model && !phone && html`<span class="cv-chip" title=${t('agents.info.model')}>${model}</span>`}
          ${state === 'working' && !canSend ? html`<button type="button" class="send cm-send stop" aria-label=${t('agents.composer.interrupt')} title=${t('agents.composer.interrupt_hint')}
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
const uploadName = p => p.split('/').pop().replace(/^paste-\d+-/, '');
function Prompt({ text, sessionId }) {
  if (/^\[Request interrupted by user[^\]]*\]$/.test(text.trim())) return html`<div class="cv-note">${t('conv.interrupted')}</div>`;
  const files = [...text.matchAll(UPLOAD)].map(m => m[1]);
  const rest = text.replace(UPLOAD, ' ').trim();
  const images = files.filter(f => IMAGE_EXT.test(f)).map(f => ({ path: f, name: uploadName(f), src: sessionFileURL(sessionId, f) }));
  const others = files.filter(f => !IMAGE_EXT.test(f));
  return html`<div class="msg-user" data-mark="user">
    ${images.length > 0 && html`<div class="cv-thumbs">${images.map((im, i) => html`<button type="button" key=${im.path} class="cv-thumb" title=${im.name}
      aria-label=${t('lightbox.open', { name: im.name })} onClick=${() => openImages(images, i)}><img src=${im.src} alt="" loading="lazy" /></button>`)}</div>`}
    ${others.length > 0 && html`<div class="cv-atts">${others.map(f => html`<span class="cv-att" title=${f}><${Icon} n="file" />${uploadName(f)}</span>`)}</div>`}
    ${rest && html`<div class="bubble">${rest}</div>`}</div>`;
}

// Ce qu'une réponse montre : fichiers cités, images écrites par l'agent,
// sites locaux et éléments envoyés par loom_show. Sous le dernier message, les
// images et vidéos s'affichent en grand et les autres fichiers en cartes ;
// sur les plus anciens, tout se replie en une ligne (un clic redéplie). Un clic
// ouvre la visionneuse plein écran ; l'épingle garde l'élément à côté du fil.
const VIDEO_FILE = /\.(?:mp4|webm|mov|m4v)$/i;
const kindOf = it => it.kind === 'port' ? 'site' : IMAGE_EXT.test(it.path) ? 'image' : VIDEO_FILE.test(it.path) ? 'video' : 'file';
const dirOf = p => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '');
// Adresse d'une image ou d'une vidéo montrée : un fichier hors du dossier de
// la session passe d'abord par les permissions de pièce jointe.
function useItemSrc(item, session) {
  const inside = !item.path.startsWith('/');
  const [src, setSrc] = useState(() => (inside ? sessionFileURL(session.id, item.path) : ''));
  useEffect(() => {
    if (inside) { setSrc(sessionFileURL(session.id, item.path)); return; }
    let live = true;
    prepareItem(item, session).then(r => { if (live) setSrc(previewFileURL(r.item, session)); }).catch(() => { if (live) setSrc(null); });
    return () => { live = false; };
  }, [item.path, session.id]);
  return src;
}
function ItemThumb({ item, session, onOpen, onFail }) {
  const src = useItemSrc(item, session);
  useEffect(() => { if (src === null) onFail(); }, [src]);
  return src ? html`<${Thumb} class="cv-media-img" src=${src} name=${itemTitle(item)} onOpen=${onOpen} onFail=${onFail} />` : null;
}
function ItemVideo({ item, session, onFail }) {
  const src = useItemSrc(item, session);
  useEffect(() => { if (src === null) onFail(); }, [src]);
  return src ? html`<video controls playsinline preload="metadata" src=${src} onError=${onFail}></video>` : null;
}

const NO_SHOWN = [];
export function TurnPreviews({ items, sessionId, last }) {
  const [open, setOpen] = useState(null);
  const [gone, setGone] = useState(() => new Set());
  const pinned = useStore(pins, st => pinsOf(st, sessionId));
  const session = useMemo(() => ({ id: sessionId, agent: true }), [sessionId]);
  const visible = items.filter(x => !gone.has(previewKey(x)));
  if (!visible.length) return null;
  const unfolded = open ?? last;
  const lost = it => setGone(g => new Set(g).add(previewKey(it)));
  const show = it => openViewer(visible, visible.indexOf(it), session);
  const isPin = it => pinned.some(p => previewKey(p) === previewKey(it));
  const pinBtn = it => html`<button type="button" class=${cls('cv-pv-pin', isPin(it) && 'on')} aria-pressed=${isPin(it)}
    title=${t(isPin(it) ? 'viewer.unpin' : 'viewer.pin')} aria-label=${t(isPin(it) ? 'viewer.unpin' : 'viewer.pin')}
    onClick=${e => { e.stopPropagation(); togglePin(sessionId, it); }}><${Icon} n="pin" /></button>`;
  const media = visible.filter(it => kindOf(it) === 'image'), videos = visible.filter(it => kindOf(it) === 'video');
  const cards = visible.filter(it => kindOf(it) === 'file' || kindOf(it) === 'site');
  const size = media.length === 1 ? 'one' : media.length === 2 ? 'two' : 'many';
  const icon = it => it.kind === 'port' ? 'globe' : matchRenderer(it)?.icon || 'file';
  if (!unfolded) return html`<div class="cv-media folded">
    ${visible.map(it => kindOf(it) === 'image'
      ? html`<${ItemThumb} key=${previewKey(it)} item=${it} session=${session} onOpen=${() => setOpen(true)} onFail=${() => lost(it)} />`
      : html`<button type="button" key=${previewKey(it)} class="cv-pv-chip" title=${it.path} onClick=${() => setOpen(true)}><${Icon} n=${icon(it)} /><span class="trunc">${itemTitle(it)}</span></button>`)}
    <button type="button" class="cv-media-fold" aria-expanded="false" onClick=${() => setOpen(true)}>${t('conv.media.unfold', { n: visible.length })}<${Icon} n="chevron" class="caret" /></button>
  </div>`;
  return html`<div class="cv-pv">
    ${media.length > 0 && html`<div class=${cls('cv-media open', size)}>${media.map(it => html`<div key=${previewKey(it)} class="cv-media-item">
      <${ItemThumb} item=${it} session=${session} onOpen=${() => show(it)} onFail=${() => lost(it)} />
      ${pinBtn(it)}</div>`)}</div>`}
    ${videos.map(it => html`<div key=${previewKey(it)} class="cv-media-item cv-video">
      <${ItemVideo} item=${it} session=${session} onFail=${() => lost(it)} />${pinBtn(it)}</div>`)}
    ${cards.length > 0 && html`<div class="cv-pv-cards">${cards.map(it => html`<div key=${previewKey(it)} role="button" tabIndex="0" class="cv-pv-card"
      title=${it.path} onClick=${() => show(it)} onKeyDown=${e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); show(it); } }}>
      <span class="cv-pv-ico"><${Icon} n=${icon(it)} /></span>
      <span class="cv-pv-txt"><b class="trunc">${itemTitle(it)}</b><small class="trunc">${it.kind === 'port' ? 'localhost:' + it.port + (it.path || '') : dirOf(it.path) || t('conv.media.file')}</small></span>
      ${pinBtn(it)}<${Icon} n="expand" class="cv-pv-go" /></div>`)}</div>`}
    ${!last && html`<button type="button" class="cv-media-fold" aria-expanded="true" onClick=${() => setOpen(false)}>${t('conv.media.fold')}<${Icon} n="chevron" class="caret" /></button>`}
  </div>`;
}

function Turn({ turn, tools, waiting, loadDiff, model, workingDir, onReview, sessionId, last, shownByAgent }) {
  const changes = useMemo(() => changedFiles(turn.edits), [turn.edits]);
  const answerHtml = useMemo(() => (turn.answer ? md(turn.answer) : ''), [turn.answer]);
  const shown = useMemo(() => turnPreviewItems(turn, workingDir, shownByAgent), [turn.answer, turn.items, turn.work, turn.edits, workingDir, shownByAgent]);
  if (turn.live) {
    return html`<div class="cv-turn msg-ai" data-mark="ai">
      <${WorkItems} items=${turn.items} live />
      ${waiting ? html`<${Step} live>${t('agents.tray.waiting')}</${Step}>`
        : tools.length ? tools.map(x => html`<${Step} key=${x.id || x.command} live since=${x.startedAt}>${t('conv.running')} <code>${x.command}</code></${Step}>`)
        : html`<${Step} live since=${turn.start || Date.now()}>${t('conv.working')}</${Step}>`}
      ${shown.length > 0 && html`<${TurnPreviews} items=${shown} sessionId=${sessionId} last=${true} />`}
      <${Changes} changes=${changes} loadDiff=${loadDiff} onReview=${onReview} />
    </div>`;
  }
  return html`<div class="cv-turn msg-ai" data-mark="ai">
    ${turn.work.length > 0 && html`<${WorkFold} label=${workLabel(turn.ms)}><${WorkItems} items=${turn.work} /></${WorkFold}>`}
    ${answerHtml && html`<div class="md" dangerouslySetInnerHTML=${{ __html: answerHtml }}></div>`}
    ${shown.length > 0 && html`<${TurnPreviews} items=${shown} sessionId=${sessionId} last=${last} />`}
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
  const scroller = useRef(), root = useRef();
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
    if ((cliOf(session.mode).edits ?? EDIT_MODES.has(session.mode)) && (force || !editsInflight.current)) {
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
  const nativeConversation = useRef(session.resumeSessionId);
  useEffect(() => {
    if (nativeConversation.current === session.resumeSessionId) return;
    nativeConversation.current = session.resumeSessionId;
    stick.current = true;
    setCount(30);
    load(true, { force: true });
  }, [session.resumeSessionId, load]);

  // Fin d'un tour : le CLI finit souvent d'écrire juste après. Deux
  // relectures rattrapent le dernier message entier sans recharger la page.
  const wasLive = useRef(live);
  useEffect(() => {
    if (wasLive.current && !live) {
      load(true, { force: true });
      const timer = setTimeout(() => load(true, { force: true }), 1500);
      wasLive.current = live;
      return () => clearTimeout(timer);
    }
    wasLive.current = live;
    return undefined;
  }, [live, load]);

  // Session ouverte sans conversation lue (démarrage, reprise, conversation
  // rouverte dans le CLI) : le moteur la retrouve un peu après, la vue suit
  // sans rechargement de la page.
  const empty = Array.isArray(blocks) && blocks.length === 0;
  useEffect(() => {
    if (live || !empty || state === 'stopped') return undefined;
    const timer = setInterval(() => { if (!document.hidden) load(false); }, 3000);
    return () => clearInterval(timer);
  }, [id, live, empty, state, load]);

  // Pendant un tour, la transcription grandit sans événement dédié pour la
  // plupart des CLI : relecture régulière tant que la session travaille.
  useEffect(() => {
    if (!live) { setTools(prev => prev.length ? [] : prev); return; }
    let n = 0, alive = true, toolsBusy = false;
    const pollTools = () => {
      if (!(cliOf(session.mode).activeTools ?? TOOL_MODES.has(session.mode)) || toolsBusy) return;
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
  // Ce que l'agent a montré avec loom_show, rangé sous le message de son heure.
  const shownList = useShownItems(id);
  const agentShown = useMemo(() => {
    const byTurn = new Map();
    for (const it of shownList) {
      const at = Number(it.at) || 0;
      const i = turns.findLastIndex(tu => !tu.command && (tu.start || 0) <= at);
      const turn = turns[i >= 0 ? i : turns.length - 1];
      if (!turn) continue;
      byTurn.set(turn.key, [...(byTurn.get(turn.key) || []), it]);
    }
    return byTurn;
  }, [shownList, turns]);
  // Tout ce que la session a cité, tour par tour : les aperçus suivent chaque
  // nouveau message, les plus anciens passent dans l'historique.
  useEffect(() => { notePreviewMentions(id, collectTurnMentions(turns, session.workingDir)); }, [id, turns, session.workingDir]);
  const onPreview = useCallback(path => openPreview(id, path), [id]);
  const onReview = useCallback(() => openPanelTab('changes'), []);
  const onThreadClick = useCallback(e => {
    if (window.getSelection?.()?.toString()) return;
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
  useThreadScroll(scroller, stick, [blocks === null]);
  useDockHeight(root);
  // Demande envoyée, pas encore lue chez le CLI : visible tout de suite.
  const sent = useStore(sentPrompts, s => s.byId[id]);
  const arrived = !!sent && promptArrived(turns, sent);
  useEffect(() => { if (sent && (arrived || Date.now() - sent.at > 180000)) setSent(id, null); }, [sent, arrived, id]);
  useEffect(() => { if (sent) stick.current = true; }, [sent]);
  // Un CLI lu à l'écran ne rend pas ses demandes : son terminal fait foi.
  const showSent = sent && !arrived && Date.now() - sent.at <= 180000 && capsOf(session.mode).transcript !== 'screen';
  return html`<div class=${cls('cm-conv', compact && 'compact')} ref=${root}>
    <div class="cv-wrap">
      ${!compact && !phone && html`<${Minimap} scroller=${scroller} />`}
      <div class="thread" ref=${scroller}>
        <div class="thread-in up-inline-preview" onClick=${onThreadClick}>
          ${blocks === null && !failed && html`<div class="skeleton" style="height:64px"></div><div class="skeleton" style="height:120px;width:80%"></div>`}
          ${failed && html`<div class="msg-err"><${Icon} n="alert" /><span>${t('agents.conv.unavailable')} — ${failed}</span></div>`}
          ${blocks && !hasPrompt && !showSent && !submitted && session.mode !== 'shell' && html`<${ResumeStart} session=${session} starting=${state === 'starting'} onTerminal=${terminalVisible ? null : onTerminal} />`}
          ${blocks && !hasPrompt && !showSent && submitted && !terminalVisible && session.mode !== 'shell' && html`<div class=${cls('cm-boot anim-rise', submitted && 'live')}>
            <div class="cm-boot-h"><b>${state === 'starting' ? t('agents.conv.empty_starting', { cli: cli.label }) : submitted ? t('agents.conv.live_title', { cli: cli.label }) : t('agents.conv.boot_title', { cli: cli.label })}</b>
              <span class="muted">${submitted ? t('agents.conv.live_text') : t('agents.conv.boot_text')}</span></div>
            <div class="cm-boot-term"><${AgentTerminal} sessionId=${id} mode=${session.mode} workingDir=${session.workingDir} scrollback=${2000} /></div></div>`}
          ${blocks && !hasPrompt && !showSent && session.mode === 'shell' && html`<div class="cm-conv-empty">
            <p>${t('agents.conv.empty', { cli: cli.label })}</p></div>`}
          ${hasPrompt && capsOf(session.mode).transcript === 'screen' && html`<p class="cm-screen-note muted"><${Icon} n="info" />${t('agents.conv.screen_note')}</p>`}
          ${turns.length > count && html`<button type="button" class="cv-more" onClick=${() => { stick.current = false; setCount(count + 30); }}>${t('conv.earlier', { n: turns.length - count })}</button>`}
          ${turns.slice(-count).map(turn => turn.command ? html`<${CommandTurn} key=${turn.key} command=${turn.command} />` : html`<div key=${turn.key} class="cv-pair">
            <${Prompt} text=${turn.prompt} sessionId=${id} />
            <${Turn} turn=${turn} sessionId=${id} last=${turn === turns[turns.length - 1]} shownByAgent=${agentShown.get(turn.key) || NO_SHOWN} tools=${turn.live ? tools : EMPTY_TOOLS} waiting=${turn.live && pending > 0} loadDiff=${loadDiff} model=${model} workingDir=${session.workingDir} onPreview=${onPreview} onReview=${onReview} />
          </div>`)}
          ${showSent && html`<div class="cv-pair cv-sent" key="sent">
            <${Prompt} text=${sent.text} sessionId=${id} />
            ${!turns.at(-1)?.live && html`<div class="cv-turn msg-ai"><${Step} live since=${sent.at}>${t('conv.working')}</${Step}></div>`}
          </div>`}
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
const EDIT_MODES = new Set(['claude', 'codex', 'opencode', 'pi']);
const TOOL_MODES = new Set(['claude', 'codex', 'antigravity', 'opencode', 'pi']);

