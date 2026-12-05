// Page Bots. #/bots : les bots connectés et l'ajout d'un bot. #/bots/<bot> :
// une nouvelle conversation avec lui ; #/bots/<bot>/<conversation> : une
// conversation existante, qu'elle ait commencé dans Loom, sur Matrix ou par
// une tâche planifiée. La fiche du bot s'ouvre à droite.
import { html, useState, useEffect, useRef, useLayoutEffect, useStore, cls } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { md } from '../chat/md.js';
import { Icon } from '../../ui/icons.js';
import { Empty, OverflowMenu } from '../../ui/controls.js';
import { go, app } from '../../core/state.js';
import { usePhone } from '../../core/viewport.js';
import { BackButton } from '../../app/phone-nav.js';
import { Minimap } from '../conversation/minimap.js';
import { JumpBottom, Step, WorkFold } from '../conversation/kit.js';
import { useThreadScroll, useDockHeight } from '../conversation/scroll.js';
import { bots, watchBots, watchSessions, refreshSessions, refreshOverview, loadMessages, sendToBot, toolLabel, runAction, loadModels, deleteBot, refreshBots, refreshFound } from './store.js';
import { toast, confirm } from '../../ui/dialog.js';
import { sessionTitle, sourceLabel, FoundRow, BotFace, since } from './side.js';
import { BotSheet, TABS, tabLabel } from './sheet.js';
import { BotDialog } from './edit.js';

function Tools({ tools, live }) {
  if (!tools?.length) return null;
  const steps = tools.map((x, i) => html`<${Step} key=${i} icon=${x.failed ? 'alert' : 'tool'} live=${live && i === tools.length - 1 && !x.done} title=${x.preview}>
    ${toolLabel(x.name)}${x.preview && html`<span class="cv-meta mono"> ${x.preview}</span>`}</${Step}>`);
  if (live || tools.length < 3) return html`<div class="bot-tools">${steps}</div>`;
  return html`<${WorkFold} label=${t('bots.used_tools', { n: tools.length })}>${steps}</${WorkFold}>`;
}

const CHOICE = { once: 'bots.allow_once', session: 'bots.allow_session', always: 'bots.allow_always', deny: 'bots.deny' };

// Le bot attend un accord avant une commande : on répond ici, comme dans
// l'app Hermes, et le tour reprend.
function Approval({ a, onAnswer }) {
  const [busy, setBusy] = useState('');
  const answer = async c => { setBusy(c); await onAnswer(c); setBusy(''); };
  if (a.answered) return html`<p class="note">${a.answered === 'deny' ? t('bots.denied') : t('bots.allowed')}</p>`;
  const choices = (a.choices?.length ? a.choices : ['once', 'deny']).filter(c => CHOICE[c]);
  return html`<div class="card bot-approval" role="group" aria-label=${t('bots.approval')}>
    <b>${t('bots.approval')}</b>
    ${a.text && html`<p>${a.text}</p>`}
    ${a.command && html`<pre class="mono">${a.command}</pre>`}
    <div class="bot-row-actions">${choices.map(c => html`<button key=${c} class=${cls('btn sm', c === 'once' && 'primary')} disabled=${!!busy} onClick=${() => answer(c)}>${t(CHOICE[c])}</button>`)}</div>
  </div>`;
}

// Le bot pose une question pendant son tour (son outil clarify) : on répond
// d'un choix, en quelques mots, ou on passe, et le tour reprend.
function Question({ q, onReply }) {
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  const reply = async a => { setBusy(true); await onReply(q, a); setBusy(false); };
  if (q.answered !== undefined) return html`<p class="note">${q.answered ? t('bots.answered', { answer: q.answered }) : q.gone ? t('bots.question_gone') : t('bots.question_skipped')}</p>`;
  return html`<div class="card bot-approval" role="group" aria-label=${t('bots.question')}>
    <b>${t('bots.question')}</b>
    <p>${q.text}</p>
    ${q.choices?.length > 0 && html`<div class="bot-row-actions">${q.choices.map(c => html`<button key=${c} class="btn sm" disabled=${busy} onClick=${() => reply(c)}>${c}</button>`)}</div>`}
    <form class="bot-answer" onSubmit=${e => { e.preventDefault(); if (text.trim()) reply(text.trim()); }}>
      <input class="input" value=${text} placeholder=${t('bots.answer_ph')} aria-label=${t('bots.answer_ph')} disabled=${busy} onInput=${e => setText(e.target.value)} />
      <button class="btn sm primary" type="submit" disabled=${busy || !text.trim()}>${t('bots.answer')}</button>
      <button class="btn sm" type="button" disabled=${busy} onClick=${() => reply('')}>${t('bots.skip')}</button>
    </form>
  </div>`;
}

function Message({ m, live, onAnswer, onReply }) {
  if (m.role === 'user') return html`<div class="msg-user"><div class="bubble">${m.text}</div></div>`;
  return html`<div class="msg-ai">
    ${m.notes?.map((n, i) => html`<p key=${i} class="bot-note muted">${n}</p>`)}
    <${Tools} tools=${m.tools} live=${live} />
    ${m.approval && html`<${Approval} a=${m.approval} onAnswer=${onAnswer} />`}
    ${m.asks?.map(q => html`<${Question} key=${q.prompt} q=${q} onReply=${onReply} />`)}
    ${m.text ? html`<div class="md" dangerouslySetInnerHTML=${{ __html: md(m.text) }}></div>`
      : live && !m.tools?.length && html`<${Step} live since=${m.since}>${t('bots.thinking')}</${Step}>`}
    ${m.error && html`<p class="note warn" role="alert">${m.error}</p>`}
    ${m.stopped && html`<p class="note">${t('bots.stopped')}</p>`}
  </div>`;
}

// Le modèle du prochain message : celui de Hermes par défaut, ou un autre
// de ses fournisseurs connectés. Le choix est gardé pour ce bot.
function ModelPick({ bot, value, onChange }) {
  const [models, setModels] = useState(null);
  useEffect(() => { let alive = true; loadModels(bot.id).then(m => alive && setModels(m)); return () => { alive = false; }; }, [bot.id]);
  if (!models?.providers?.length) return html`<span class="bot-via muted">${t('bots.via', { engine: bots.get().kinds.find(k => k.id === bot.kind)?.label || bot.kind })}</span>`;
  const cur = models.current?.model;
  return html`<select class="bot-model" aria-label=${t('bots.model')} title=${t('bots.model')} value=${value} onChange=${e => onChange(e.target.value)}>
    <option value="">${cur ? t('bots.model_default', { model: cur }) : t('bots.model_default_plain')}</option>
    ${models.providers.map(p => html`<optgroup key=${p.id} label=${p.name}>${p.models.map(m => html`<option key=${m} value=${p.id + '|' + m}>${m}</option>`)}</optgroup>`)}
  </select>`;
}

function Composer({ bot, busy, onSend, onStop }) {
  const [text, setText] = useState('');
  const key = 'loom.bots.model.' + bot.id;
  const [model, setModel] = useState(() => { try { return localStorage.getItem(key) || ''; } catch (_) { return ''; } });
  const pick = v => { setModel(v); try { v ? localStorage.setItem(key, v) : localStorage.removeItem(key); } catch (_) {} };
  const ta = useRef();
  useLayoutEffect(() => { const el = ta.current; if (!el) return; el.style.height = 'auto'; el.style.height = Math.min(el.scrollHeight, 240) + 'px'; }, [text]);
  const submit = () => {
    const v = text.trim(); if (!v || busy) return;
    const [provider, m] = model ? model.split('|') : ['', ''];
    onSend(v, m ? { model: m, provider } : {}); setText('');
  };
  return html`<div class="composer-wrap"><div class="composer">
    <textarea ref=${ta} rows="1" value=${text} placeholder=${t('bots.write_to', { name: bot.name })} aria-label=${t('chat.composer.message')}
      onInput=${e => setText(e.target.value)} onKeyDown=${e => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); submit(); } }}></textarea>
    <div class="composer-bar"><${ModelPick} bot=${bot} value=${model} onChange=${pick} /><span class="grow"></span>
      ${busy ? html`<button class="send stop" aria-label=${t('chat.composer.arreter')} onClick=${onStop}><${Icon} n="stop" /></button>`
        : html`<button class="send" aria-label=${t('chat.composer.envoyer')} disabled=${!text.trim()} onClick=${submit}><${Icon} n="arrowUp" /></button>`}
    </div>
  </div></div>`;
}

function BotChat({ bot, sid, phone }) {
  const [items, setItems] = useState(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [sheet, setSheet] = useState(() => { try { return localStorage.getItem('loom.bots.sheet') !== '0'; } catch (_) { return true; } });
  const abort = useRef(null), run = useRef('');
  const box = useRef(), stick = useRef(true), col = useRef();
  const session = useStore(bots, s => (s.sessions[bot.id] || []).find(x => x.id === sid));
  const remoteLive = useStore(bots, s => s.overview[bot.id]?.current?.id === sid && !!sid);
  // La conversation suit ce qui arrive d'ailleurs (Matrix, l'app Hermes, une
  // tâche) : la liste est relue souvent, et les messages quand elle change.
  const shown = useRef(''), [synced, setSynced] = useState(0), [, tick] = useState(0);
  const stampOf = x => x ? x.messages + ':' + x.last_active : '';
  const stamp = stampOf(session);
  useEffect(() => watchSessions(bot.id), [bot.id]);
  useEffect(() => { const id = setInterval(() => tick(n => n + 1), 30000); return () => clearInterval(id); }, []);
  useEffect(() => {
    if (!sid || !stamp || busy || abort.current || items === null) return undefined;
    if (!shown.current) { shown.current = stamp; return undefined; }
    if (shown.current === stamp) return undefined;
    shown.current = stamp;
    let alive = true;
    loadMessages(bot.id, sid).then(m => { if (alive && !abort.current) { setItems(m); setSynced(Date.now()); } }).catch(() => {});
    return () => { alive = false; };
  }, [stamp, busy, items === null]);
  useEffect(() => {
    if (!remoteLive) return undefined;
    const id = setInterval(() => document.visibilityState === 'visible' && refreshOverview(bot.id), 6000);
    return () => clearInterval(id);
  }, [remoteLive, bot.id]);
  useThreadScroll(box, stick, [items === null]);
  useDockHeight(col);
  useLayoutEffect(() => { const el = box.current; if (el && stick.current) el.scrollTop = el.scrollHeight; });
  useEffect(() => {
    if (abort.current) return; // la conversation vient d'être créée par l'envoi en cours
    setError(''); shown.current = '';
    if (!sid) { setItems([]); return; }
    setItems(null);
    let alive = true;
    loadMessages(bot.id, sid).then(m => { if (alive) { setItems(m); setSynced(Date.now()); } }).catch(e => { if (alive) { setItems([]); setError(e.message); } });
    return () => { alive = false; };
  }, [bot.id, sid]);
  const toggleSheet = () => { const v = !sheet; setSheet(v); try { localStorage.setItem('loom.bots.sheet', v ? '1' : '0'); } catch (_) {} };

  const send = async (text, opts) => {
    const ctl = new AbortController(); abort.current = ctl; run.current = '';
    stick.current = true; setBusy(true);
    const reply = { role: 'assistant', text: '', tools: [], since: Date.now() };
    setItems(x => [...(x || []), { role: 'user', text }, reply]);
    const patch = fn => setItems(x => { const next = [...x]; const last = { ...next[next.length - 1] }; fn(last); next[next.length - 1] = last; return next; });
    try {
      await sendToBot(bot.id, sid, text, ev => {
        if (ev.type === 'session' && ev.session) go('bots', bot.id, ev.session);
        else if (ev.type === 'run') run.current = ev.run;
        else if (ev.type === 'commentary') patch(m => { m.notes = [...(m.notes || []), ev.text]; });
        else if (ev.type === 'approval') patch(m => { m.approval = { run: ev.run || run.current, prompt: ev.prompt, command: ev.command, text: ev.text, choices: ev.choices }; });
        else if (ev.type === 'clarify') patch(m => { m.asks = [...(m.asks || []).filter(q => q.prompt !== ev.prompt), { run: ev.run || run.current, prompt: ev.prompt, text: ev.text, choices: ev.choices }]; });
        else if (ev.type === 'clarify_done') patch(m => { m.asks = (m.asks || []).map(q => q.prompt === ev.prompt && q.answered === undefined ? { ...q, answered: '', gone: true } : q); });
        else if (ev.type === 'approval_done') patch(m => { if (m.approval && !m.approval.answered) m.approval = { ...m.approval, answered: 'once' }; });
        else if (ev.type === 'delta') patch(m => { m.text += ev.text; });
        else if (ev.type === 'tool') patch(m => { m.tools = [...m.tools, { name: ev.name, preview: ev.preview }]; });
        else if (ev.type === 'tool_done') patch(m => { const i = m.tools.map(x => x.name).lastIndexOf(ev.name); if (i >= 0) m.tools = m.tools.map((x, j) => j === i ? { ...x, done: true, failed: ev.failed } : x); });
        else if (ev.type === 'error') patch(m => { m.error = ev.text; });
        else if (ev.type === 'stopped') patch(m => { m.stopped = true; });
      }, ctl.signal, opts);
    } catch (e) {
      if (e.name !== 'AbortError') patch(m => { m.error = e.message; });
    } finally {
      abort.current = null; run.current = ''; setBusy(false);
      // Ce tour est déjà affiché : sa trace dans la liste ne recharge rien.
      refreshSessions(bot.id).then(() => {
        const now = (bots.get().sessions[bot.id] || []).find(x => x.id === app.get().route.id);
        shown.current = stampOf(now); setSynced(Date.now());
      });
      refreshOverview(bot.id);
    }
  };
  // Arrêter, c'est demander à Hermes d'interrompre le tour (couper le flux
  // seul le laisserait tourner) ; le flux se ferme ensuite de lui-même.
  const stop = async () => {
    const ctl = abort.current;
    if (run.current) {
      const r = await runAction(bot.id, run.current, 'stop');
      if (r?.ok) { setTimeout(() => { if (abort.current === ctl) ctl?.abort(); }, 8000); return; }
    }
    ctl?.abort();
  };
  const answer = async choice => {
    const last = items?.[items.length - 1];
    const a = last?.approval;
    if (!a?.run) return;
    const r = await runAction(bot.id, a.run, 'approval', { prompt: a.prompt || '', choice });
    if (!r?.ok) { toast(r?.error || t('bots.save_failed'), 'err'); return; }
    setItems(x => { const next = [...x]; const m = { ...next[next.length - 1] }; m.approval = { ...m.approval, answered: choice }; next[next.length - 1] = m; return next; });
  };

  const replyTo = async (q, text) => {
    const r = await runAction(bot.id, q.run, 'clarify', { prompt: q.prompt, answer: text });
    if (!r?.ok) { toast(r?.error || t('bots.save_failed'), 'err'); return; }
    setItems(x => x.map(m => m.asks?.some(a => a.prompt === q.prompt) ? { ...m, asks: m.asks.map(a => a.prompt === q.prompt ? { ...a, answered: text } : a) } : m));
  };

  const title = session ? sessionTitle(session) : sid ? '' : t('bots.new_conversation');
  const online = bot.status?.online;
  return html`<div class="view chat-view bot-chat">
    <div class="chat-col" ref=${col}>
      <header class=${cls('topbar bot-top', phone && 'phone-session-head')}>
        ${phone && html`<${BackButton} />`}
        <a class="bot-top-id" href=${'#/bots/' + encodeURIComponent(bot.id)} title=${t('bots.new_conversation')}>
          <${BotFace} b=${bot} size=${28} off=${!online} />
          <span><b>${bot.name}</b><small>${title}${session?.source ? ' · ' + sourceLabel(session.source) : ''}</small></span></a>
        ${!phone && html`<${BotTabs} bot=${bot} cur="" />`}
        <span class="grow"></span>
        ${sid && synced > 0 && !phone && html`<small class="muted bot-synced" title=${new Date(synced).toLocaleString()}>${t('bots.synced', { when: since(synced) })}</small>`}
        <button class=${cls('icon-btn', sheet && 'on')} aria-label=${t('bots.sheet')} title=${t('bots.sheet')} onClick=${toggleSheet}><${Icon} n=${phone ? 'more' : 'panel'} /></button>
      </header>
      <div class="cv-wrap">${!phone && items?.length > 2 && html`<${Minimap} scroller=${box} />`}
        <div class="thread" ref=${box}>
          ${items === null ? html`<div class="thread-in"><div class="skeleton" style="height:44px;width:46%;margin-left:auto"></div><div class="skeleton" style="height:16px;width:80%;margin-top:26px"></div></div>`
            : !items.length ? html`<div class="welcome anim-rise"><div class="welcome-in bot-welcome">
                <${BotFace} b=${bot} size=${72} />
                <h1>${bot.name}</h1><p>${error || bot.role || t('bots.welcome')}</p></div></div>`
            : html`<div class="thread-in">${items.map((m, i) => html`<${Message} key=${i} m=${m} live=${busy && i === items.length - 1} onAnswer=${answer} onReply=${replyTo} />`)}
                ${remoteLive && !busy && html`<div class="msg-ai"><${Step} live>${t('bots.answering_elsewhere', { name: bot.name })}</${Step}></div>`}</div>`}
        </div><${JumpBottom} scroller=${box} watch=${items?.length || 0} /></div>
      <${Composer} bot=${bot} busy=${busy} onSend=${send} onStop=${stop} />
    </div>
    ${!phone && html`<aside class=${cls('insp bot-insp', sheet && 'open')} aria-hidden=${String(!sheet)}><div class="insp-in">
      <header class="insp-head"><b class="insp-title">${t('bots.sheet')}</b><span class="grow"></span><button class="icon-btn" aria-label=${t('inspector.inspector.fermer_le_panneau')} onClick=${toggleSheet}><${Icon} n="close" /></button></header>
      <div class="insp-scroll">${sheet && html`<${BotSheet} bot=${bot} />`}</div></div></aside>`}
    ${phone && sheet && html`<div class="bot-phone-sheet"><${BotSheet} bot=${bot} /></div>`}
  </div>`;
}

// Les pages d'un bot : sa conversation, puis sa fiche, ses tâches, son
// activité et sa synchro, chacune en pleine page (#/bots/<bot>/@<onglet>).
const tabHref = (bot, tab) => '#/bots/' + encodeURIComponent(bot.id) + (tab ? '/@' + tab : '');
function BotTabs({ bot, cur }) {
  return html`<nav class="bot-page-tabs" aria-label=${bot.name}>
    <a href=${tabHref(bot, '')} aria-current=${!cur ? 'page' : undefined}>${t('bots.tab_chat')}</a>
    ${TABS.map(v => html`<a key=${v} href=${tabHref(bot, v)} aria-current=${cur === v ? 'page' : undefined}>${tabLabel(v)}</a>`)}
  </nav>`;
}

function BotPage({ bot, tab, phone }) {
  const st = bot.status || {};
  const kind = bots.get().kinds.find(k => k.id === bot.kind);
  return html`<div class="view page"><div class="page-in bot-page">
    <header class="bot-page-h">
      ${phone && html`<${BackButton} />`}
      <${BotFace} b=${bot} size=${52} off=${!st.online} />
      <div><h1>${bot.name}</h1><p class="muted">${[bot.role || kind?.label, st.online ? t('bots.online') : t('bots.offline')].filter(Boolean).join(' · ')}</p></div>
    </header>
    <${BotTabs} bot=${bot} cur=${tab} />
    <${BotSheet} key=${bot.id} bot=${bot} page tab=${tab} />
  </div></div>`;
}

// Ouvrir le bot sur un onglet de sa fiche, en pleine page.
function openSheet(b, tab) { location.hash = tabHref(b, tab); }

const syncLabel = s => !s?.own_key ? t('bots.home_shared_key') : s.mode === 'copy' ? t('bots.sync_tools_copy') : t('bots.home_tools');

// Un bot dans la liste : qui il est, où il tourne, ses canaux, et comment il
// se sert de Loom ; le menu mène à sa fiche, sa synchro ou son retrait.
function BotLine({ b, onEdit }) {
  const st = b.status || {};
  const kind = bots.get().kinds.find(k => k.id === b.kind);
  const machine = bots.get().installs.find(i => i.machine === b.machine)?.machine_name || '';
  const channels = (st.channels || []).filter(c => c.state === 'connected').map(c => c.name.charAt(0).toUpperCase() + c.name.slice(1));
  const remove = async () => {
    if (!await confirm(t('bots.remove_title', { name: b.name }), t('bots.remove_text'), { danger: true, ok: t('bots.remove') })) return;
    const r = await deleteBot(b.id);
    if (!r?.ok) { toast(r?.error || t('bots.save_failed'), 'err'); return; }
    refreshBots(); refreshFound(true);
  };
  return html`<div class="set-line bot-line">
    <a class="bot-line-id" href=${'#/bots/' + encodeURIComponent(b.id)}>
      <${BotFace} b=${b} size=${34} off=${!st.online} />
      <span class="set-label"><span>${b.name}</span>
        <small>${[b.role || kind?.label || b.kind, machine, st.online ? channels.join(', ') || t('bots.online') : t('bots.offline')].filter(Boolean).join(' · ')}</small></span>
      ${st.active_runs > 0 && html`<span class="loom-pulse" aria-hidden="true"><i></i><i></i><i></i><i></i></span>`}
    </a>
    <div class="set-c"><span class="muted">${syncLabel(b.sync)}</span>
      <${OverflowMenu} label=${t('bots.actions', { name: b.name })} items=${[
        { label: t('bots.open'), icon: 'chat', run: () => go('bots', b.id) },
        { label: t('bots.tab_profile'), icon: 'info', run: () => openSheet(b, 'profile') },
        { label: t('bots.tab_sync'), icon: 'refresh', run: () => openSheet(b, 'sync') },
        { label: t('bots.edit'), icon: 'edit', run: () => onEdit(b) },
        '-',
        { label: t('bots.remove'), icon: 'trash', danger: true, run: remove },
      ]} /></div>
  </div>`;
}

function BotsHome({ phone }) {
  const { list, loaded, kinds, adding, found, installs } = useStore(bots, s => ({ list: s.list, loaded: s.loaded, kinds: s.kinds, adding: s.adding, found: s.found, installs: s.installs }));
  const [editing, setEditing] = useState(null);
  useEffect(() => { refreshFound(); }, []);
  const setAdding = v => bots.set({ adding: v });
  return html`<div class="view page"><div class="page-in bot-home">
    <div class="page-head"><div>${!phone && html`<h1>${t('bots.title')}</h1>`}<p>${t('bots.lead')}</p></div>
      <button class="btn primary" onClick=${() => setAdding(true)}><${Icon} n="plus" />${t('bots.add')}</button></div>
    ${!loaded ? html`<div class="skeleton" style="height:72px"></div>`
      : list.length ? html`<section class="set-group"><h3>${t('bots.yours')}</h3><div class="card">${list.map(b => html`<${BotLine} key=${b.id} b=${b} onEdit=${setEditing} />`)}</div></section>`
      : html`<${Empty} icon="bot" title=${t('bots.empty_title')} text=${t('bots.empty_text')}><button class="btn primary" onClick=${() => setAdding(true)}><${Icon} n="plus" />${t('bots.add')}</button></${Empty}>`}
    ${found.length > 0 && html`<section class="set-group"><h3>${t('bots.found_title')}</h3><p class="note">${t('bots.found_note')}</p><div class="card bot-found-list">${found.map(f => html`<${FoundRow} key=${f.machine + f.profile} f=${f} />`)}</div></section>`}
    ${kinds.length > 0 && html`<section class="set-group"><h3>${t('bots.kinds')}</h3><div class="card">${kinds.map(k => {
      const here = installs.filter(i => i.kind === k.id);
      return html`<div class="set-line" key=${k.id}>
        <div class="set-l"><span class="set-label"><span>${k.label}</span>
          <small>${here.length ? t('bots.installed_on', { machines: here.map(i => i.machine_name || i.machine).join(', ') }) : t('bots.kind_hint', { port: k.default_port })}</small></span></div>
        <div class="set-c">${here.length > 0 && html`<span class="muted">${t('bots.profiles_n', { n: here.reduce((n, i) => n + (i.profiles || 0), 0) })}</span>`}
          ${k.docs && html`<a class="btn sm" href=${k.docs} target="_blank" rel="noopener">${t('bots.docs')}</a>`}</div></div>`;
    })}</div></section>`}
    ${adding && html`<${BotDialog} onClose=${b => { setAdding(false); if (b) go('bots', b.id); }} />`}
    ${editing && html`<${BotDialog} bot=${editing} onClose=${() => setEditing(null)} />`}
  </div></div>`;
}

export function BotsPage({ route }) {
  const phone = usePhone();
  const { list, loaded } = useStore(bots, s => ({ list: s.list, loaded: s.loaded }));
  // Sur ordinateur, la barre latérale suit déjà les bots.
  useEffect(() => phone ? watchBots() : undefined, [phone]);
  if (!route.sub) return html`<${BotsHome} phone=${phone} />`;
  const bot = list.find(b => b.id === route.sub);
  if (!bot) return loaded ? html`<div class="view page"><div class="page-in"><${Empty} icon="bot" title=${t('bots.unknown')}><a class="btn" href="#/bots">${t('bots.title')}</a></${Empty}></div></div>`
    : html`<div class="view page"><div class="cm-blank"><span class="spinner"></span></div></div>`;
  const tab = route.id?.startsWith('@') ? route.id.slice(1) : '';
  if (TABS.includes(tab)) return html`<${BotPage} bot=${bot} tab=${tab} phone=${phone} />`;
  return html`<${BotChat} key=${bot.id} bot=${bot} sid=${route.id || ''} phone=${phone} />`;
}

