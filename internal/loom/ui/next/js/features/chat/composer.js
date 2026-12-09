import { t } from '../../core/i18n.js';
// Composeur : zone de saisie, pièces jointes, outils de la discussion, jauge de
// contexte, envoi/arrêt. S'adapte au mode (local natif ou discussion commune).
import { html, useState, useRef, useEffect, useLayoutEffect, useStore, cls, fmtTok } from '../../core/lib.js';
import { Icon } from '../../ui/icons.js';
import { Thumb, openImages, machineFileURL, IMAGE_EXT } from '../../ui/lightbox.js';
import { Popover, Tip } from '../../ui/controls.js';
import { toast } from '../../ui/dialog.js';
import { request, get } from '../../core/api.js';
import { validData } from '../../core/shape.js';

import { runtimeCaps, runtimeKind, app } from '../../core/state.js';
import { chat, send, stop, compact, compactSession, continueSession } from './engine.js';
import { prompt } from '../../ui/dialog.js';
import { currentExec } from './picker.js';
import { attachPaste, pastedMessage, downloadPaste, MAX_MESSAGE_BYTES } from './pasted-text.js';
import { useDictation } from '../voice/dictation.js';
import { startPhoneDiscussion } from '../../app/phone-discussion.js';

// Sonde du harness par runtime (commandes « / », réglages, modes) : évite de
// relancer l'agent avant la première réponse.

export const toolOn = n => { try { return localStorage.getItem('loom.chat.' + n) === '1'; } catch (_) { return false; } };
export const setToolOn = (n, v) => { try { localStorage.setItem('loom.chat.' + n, v ? '1' : '0'); } catch (_) {} };

// Dépôt d'un fichier par morceaux de 8 Mo en base64 : le serveur attribue un id
// au premier morceau, `more:false` ferme le fichier et renvoie son chemin.
const CHUNK = 8 << 20;
const b64 = blob => new Promise((res, rej) => { const fr = new FileReader(); fr.onload = () => res(String(fr.result || '')); fr.onerror = () => rej(new Error(t("chat.composer.lecture_impossible"))); fr.readAsDataURL(blob); });
async function upload(file) {
  let id = '', off = 0, path = '';
  do {
    const end = Math.min(off + CHUNK, file.size), last = end >= file.size;
    const r = await request('/api/chat/upload', { method: 'POST', headers: { 'Content-Type': 'application/json' }, signal: new AbortController().signal,
      body: JSON.stringify({ name: file.name, data: await b64(file.slice(off, end)), id, more: !last, size: id ? 0 : file.size }) });
    const j = await r.json().catch(() => ({}));
    if (!r.ok || !j.ok) throw new Error(j.error || t("chat.composer.depot_impossible"));
    if (!validData(j, '/api/chat/upload') || (!last && typeof j.id !== 'string') || (last && typeof j.path !== 'string')) throw new Error(t('chat.composer.depot_impossible'));
    if (j.id) id = j.id;
    if (last) path = j.path;
    off = end;
  } while (off < file.size);
  return { path, name: file.name };
}

// Image jointe : l'aperçu local tant qu'il existe, sinon le fichier déposé.
const imageSrc = f => f.preview || (typeof f.path === 'string' && IMAGE_EXT.test(f.path) ? machineFileURL(f.path) : '');
function showChatImages(files, f) {
  const list = files.map(x => ({ f: x, name: x.name, src: imageSrc(x) })).filter(x => x.src);
  openImages(list, list.findIndex(x => x.f === f));
}

const EMPTY_RUNTIMES = [];
export function Composer({ phone, dock, picker } = {}) {
  const c = useStore(chat, s => ({ busy: s.busy, mode: s.mode, ctx: s.ctxUsed, session: s.session, context: s.context, notice: s.notice, starting: s.starting, engineError: s.engineError, localTarget: s.localTarget }));
  const status = useStore(app, s => s.status);
  const runtimes = useStore(app, s => s.workspace?.runtimes || EMPTY_RUNTIMES);
  const cloudProvider = useStore(app, s => s.workspace?.providers?.find(p => p.id === c.session?.provider_id && p.endpoint === c.session?.endpoint));
  const cloudFeatures = cloudProvider?.model_features?.[c.session?.model];
  const draft = useStore(app, s => phone && s.phoneDraft);
  const [text, setText] = useState(draft?.text || '');
  const dictation = useDictation(result => setText(current => [current.trimEnd(), result].filter(Boolean).join(' ')));
  const [files, setFiles] = useState([]);
  const [tools, setTools] = useState({ internet: toolOn('internet'), mcp: toolOn('mcp') });
  const [menu, setMenu] = useState(null);
  const ta = useRef(), fileIn = useRef(), pasteNumber = useRef(0), submitting = useRef(false);
  const exec = currentExec();
  const native = c.mode === 'native';
  // What this route can take: local and cloud get files and web search, agents
  // get files (they read them from disk) and keep their own tools.
  const kind = native ? 'native' : c.session ? runtimeKind(c.session.runtime_id) : '';
  const remote = !native && c.session && runtimeCaps(c.session.runtime_id).includes('remote');
  const canAttach = native || kind === 'local' || kind === 'cloud';
  const canUseTools = native || kind === 'local' || kind === 'cloud' && cloudProvider && (!cloudFeatures?.tools_known || cloudFeatures.tools);
  const toolList = canUseTools ? ['internet', 'mcp'] : [];
  const [webOn, setWebOn] = useState(null);
  useEffect(() => { get('/api/internet').then(r => setWebOn(r && r.ok !== false ? !!r.enabled : false)).catch(() => setWebOn(false)); }, []);
  const activeTools = toolList.filter(n => tools[n] && (n !== 'internet' || webOn !== false));
  const ctxMax = (status && status.ctx) || 0;
  const sc = (!native && c.session && c.session.context) || null;
  const used = native ? c.ctx : sc ? sc.used || 0 : 0, size = native ? ctxMax : sc ? sc.size || 0 : 0;
  const pct = size ? Math.min(100, used * 100 / size) : 0;
  // Native chat compacts itself at 75 %: past 90 % it is off or failing.
  const warn = native ? pct >= 90 : !!(c.session && c.session.context_warning);
  const newProject = async () => { const name = await prompt(t('chat.limit.project_title'), { message: t('chat.limit.project_text'), placeholder: t('chat.limit.project_placeholder'), ok: t('chat.limit.project_ok') }); if (name && name.trim()) continueSession(name.trim()); };

  useLayoutEffect(() => { if (draft?.focus) ta.current?.focus({ preventScroll: true }); }, []);
  useEffect(() => { const el = ta.current; if (!el) return; el.style.height = 'auto'; el.style.height = Math.min(el.scrollHeight, phone ? 132 : 240) + 'px'; }, [text, phone]);

  let blocked = '';
  // Le moteur démarre tout seul à l'envoi : seul l'absence de modèle bloque.
  if (native && !c.localTarget && status && !status.model) blocked = t("chat.composer.choisis_un_modele_pour_commencer");
  if (!native && c.session && !c.session.runtime_id) blocked = t("chat.composer.choisis_un_modele_pour_cette_discussion");
  if (!native && c.session && runtimeKind(c.session.runtime_id) === 'retired') blocked = t('runtime.retired');
  if (c.context && c.context.problem) blocked = c.context.problem;
  if (draft?.failed) blocked = t('chat.engine.impossible_de_creer_la_discussion');


  const submit = async () => {
    const localT = pastedMessage(text, files);
    if (!localT && !files.length) return;
    if (c.busy || c.starting || draft?.preparing || blocked || submitting.current) return;
    const uploaded = files.filter(f => f.path);
    if (new TextEncoder().encode(localT).length > MAX_MESSAGE_BYTES) { toast(t('chat.composer.text_too_large'), 'err'); return; }
    submitting.current = true;
    // Keep the editable draft and attachments intact until acceptance.
    try {
      const sent = await send(localT, { files: uploaded.map(f => f.path), internet: tools.internet && toolList.includes('internet'), mcp: tools.mcp && toolList.includes('mcp') });
      if (sent) { setText(current => current === text ? '' : current); setFiles(current => current.filter(f => !files.includes(f))); }
    } finally { submitting.current = false; }
  };
  useEffect(() => {
    if (!draft || draft.preparing || draft.failed) return;
    app.set({ phoneDraft: null });
    if (draft.send && draft.text === text) submit();
  }, [draft]);
  const onPaste = e => {
    if (c.busy || submitting.current) return;
    const content = e.clipboardData?.getData('text/plain') || '';
    const next = attachPaste(text, e.currentTarget.selectionStart, e.currentTarget.selectionEnd, content, pasteNumber.current + 1);
    if (!next) return;
    if (new TextEncoder().encode(pastedMessage(next.text, [...files, next.file])).length > MAX_MESSAGE_BYTES || files.length >= 32) {
      e.preventDefault(); toast(t('chat.composer.text_too_large'), 'err'); return;
    }
    e.preventDefault(); pasteNumber.current++;
    setText(next.text); setFiles(current => [...current, next.file]);
    setTimeout(() => ta.current?.setSelectionRange(next.caret, next.caret), 0);
  };
  const hint = c.notice || blocked;
  const onKey = e => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); submit(); } };
  const workdir = !native && (c.session && c.session.workdir) || '';
  const pick = async e => {
    for (const f of e.target.files || []) {
      try { const up = await upload(f); if (/^image\//.test(f.type)) up.preview = URL.createObjectURL(f); setFiles(x => [...x, up]); } catch (err) { toast(f.name + ' : ' + err.message, 'err'); }
    }
    e.target.value = '';
  };
  const toggleTool = n => { const v = !tools[n]; setToolOn(n, v); setTools({ ...tools, [n]: v }); };
  const talk = () => app.set({ voiceMode: { discussion: chat.get().sessionId || app.get().nav?.active || '', internet: tools.internet && toolList.includes('internet') } });
  const canAdd = canAttach || toolList.length > 0;
  const hasDraft = !!text.trim() || files.length > 0;
  const disabled = !!blocked || !!c.starting || draft?.preparing || !hasDraft;
  const sendBtn = c.busy ? html`<button class="send stop" aria-label=${t('chat.composer.arreter')} onClick=${stop}><${Icon} n="stop" /></button>`
    : html`<button class="send" aria-label=${t('chat.composer.envoyer')} disabled=${disabled} onClick=${submit}><${Icon} n="arrowUp" /></button>`;

  return html`<div class=${cls('composer-wrap cv-comp', phone && 'phone-composer')}>
    <div class="cv-stack">
      <div class="composer">
        ${files.length ? html`<div class="attach-row">${files.map((f, i) => html`<span class="file-pill"><${Thumb} class="file-pill-img" src=${imageSrc(f)} name=${f.name} onOpen=${() => showChatImages(files, f)} fallback=${html`<${Icon} n="file" />`} />${f.name}${typeof f.content === 'string' && html`<button title=${t('chat.composer.download_text')} aria-label=${t('chat.composer.download_text')} onClick=${() => downloadPaste(f)}><${Icon} n="download" /></button>`}<button aria-label="${t("chat.composer.retirer")}" onClick=${() => { if (f.preview) URL.revokeObjectURL(f.preview); setFiles(files.filter((_, j) => j !== i)); }}><${Icon} n="close" /></button></span>`)}</div>` : ''}
        <textarea ref=${ta} rows="1" value=${text} onInput=${e => setText(e.target.value)} onKeyDown=${onKey} onPaste=${onPaste} enterkeyhint=${phone ? 'send' : undefined}
          placeholder=${exec.name ? t("chat.composer.ecrire_a") + exec.name + '…' : t('chat.composer.placeholder')} aria-label="${t("chat.composer.message")}"></textarea>
        ${canAttach && html`<input type="file" multiple hidden ref=${fileIn} onChange=${pick} />`}
        ${phone ? html`<div class="composer-bar">
          ${canAdd && html`<button type="button" class=${cls('icon-btn composer-add', activeTools.length && 'on')} aria-label=${t('mobile.add_tools')}
            aria-haspopup="dialog" aria-expanded=${String(!!menu)} onClick=${e => setMenu(e.currentTarget)}><${Icon} n="plus" /></button>`}
          <span class="grow"></span>
          <button type="button" class=${cls('icon-btn', dictation.phase && 'on')} aria-label=${dictation.phase ? t('mobile.dictation_stop') : t('mobile.dictation')}
            aria-pressed=${String(!!dictation.phase)} disabled=${dictation.phase === 'finishing'} onClick=${dictation.toggle}>
            <${Icon} n=${dictation.phase === 'listening' ? 'stop' : 'mic'} />
          </button>
          ${c.busy || c.starting || hasDraft ? sendBtn : html`<button class="send" aria-label=${t('vm.open')} disabled=${!!dictation.phase} onClick=${talk}><${Icon} n="waveform" /></button>`}
        </div>` : html`<div class="composer-bar">
          ${canAttach && html`<button type="button" class="icon-btn" aria-label="${t("chat.composer.joindre_un_fichier")}" title=${t("chat.composer.joindre")} onClick=${() => fileIn.current.click()}><${Icon} n="plus" /></button>`}
          ${toolList.length > 0 && html`<button type="button" class=${cls('cv-ctl', (activeTools.length || menu) && 'on')} aria-haspopup="menu" aria-expanded=${String(!!menu)} onClick=${e => setMenu(e.currentTarget)}><span class="trunc">${t("chat.composer.outils")}${activeTools.length ? ' · ' + activeTools.length : ''}</span><${Icon} n="chevron" class="cv-ctl-caret" /></button>`}
          ${workdir && html`<button type="button" class="cv-ctl" title=${workdir} onClick=${() => app.set({ inspector: true })}><span class="trunc">${workdir.split('/').pop()}</span></button>`}
          <span class="grow"></span>
          ${picker}
          <button type="button" class="icon-btn vm-open" aria-label=${t('vm.open')} title=${t('vm.open')} onClick=${talk}><${Icon} n="mic" /></button>
          ${size ? html`<button type="button" class=${cls('ctx', pct >= 85 && 'hot')} title=${t("chat.composer.contexte_utilise") + used + ' / ' + size + ' tokens'} onClick=${native ? compact : compactSession}>
            <span class="ctx-ring" style=${`--p:${pct}`}></span><span>${fmtTok(used)} / ${fmtTok(size)}</span></button>` : ''}
          ${sendBtn}
        </div>`}
      </div>
      ${dock && html`<div class="composer-dock">${dock}</div>`}
      ${draft?.failed ? html`<div class="composer-hint err" role="alert">${blocked}<button class="btn sm" onClick=${() => startPhoneDiscussion(draft.folder, text, false)}>${t('agents.retry')}</button></div>`
        : c.starting ? null
        : c.engineError ? html`<div class="composer-hint err" role="alert">${c.engineError}<button class="btn sm" onClick=${submit}>${t('agents.retry')}</button></div>`
        : hint ? html`<div class="composer-hint warn">${hint}</div>`
        : !phone && html`<div class="cv-hint"><span><kbd>${t('conv.key_enter')}</kbd> ${t('conv.send')}</span><span><kbd>${t('conv.key_shift_enter')}</kbd> ${t('conv.newline')}</span></div>`}
    </div>
    ${menu && html`<${Popover} sheet label=${t('mobile.add_tools')} anchor=${menu} onClose=${() => setMenu(null)} place="above" width=${260} class=${cls('chat-tools-pop', phone && 'composer-sheet')}>
      ${phone && canAttach && html`<button type="button" class="item" onClick=${() => { setMenu(null); fileIn.current?.click(); }}><${Icon} n="paperclip" />${t('chat.composer.joindre_un_fichier')}</button>`}
      ${toolList.includes('internet') && html`<button type="button" class=${cls('item', tools.internet && webOn !== false && 'active')} disabled=${webOn === false} onClick=${() => toggleTool('internet')}><${Icon} n="globe" /><span>${t("chat.composer.recherche_web")}</span><${Tip} text=${webOn === false ? t('chat.tools.web_off') : t('chat.tools.web_tip')} /><span class="grow"></span>${tools.internet && webOn !== false && html`<${Icon} n="check" class="item-check" />`}</button>`}
      ${toolList.includes('mcp') && html`<button type="button" class=${cls('item', tools.mcp && 'active')} onClick=${() => toggleTool('mcp')}><${Icon} n="plug" /><span>${t("chat.composer.outils_mcp")}</span><${Tip} text=${t('chat.tools.mcp_tip')} /><span class="grow"></span>${tools.mcp && html`<${Icon} n="check" class="item-check" />`}</button>`}
      ${toolList.length > 0 && html`<hr /><a class="item sub" href="#/settings/internet" onClick=${() => setMenu(null)}><${Icon} n="gear" /><span>${t('chat.tools.settings')}</span></a>`}
    </${Popover}>`}
  </div>`;
}
