// Page Bots. #/bots : les bots connectés et l'ajout d'un bot. #/bots/<bot> :
// une nouvelle conversation avec lui ; #/bots/<bot>/<conversation> : une
// conversation existante, qu'elle ait commencé dans Loom, sur Matrix ou par
// une tâche planifiée. La fiche du bot s'ouvre à droite.
import { html, useState, useEffect, useRef, useLayoutEffect, useStore, cls } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { md } from '../chat/md.js';
import { Icon } from '../../ui/icons.js';
import { Empty } from '../../ui/controls.js';
import { BotAvatar } from '../../ui/bot-avatar.js';
import { go } from '../../core/state.js';
import { usePhone } from '../../core/viewport.js';
import { BackButton } from '../../app/phone-nav.js';
import { Minimap } from '../conversation/minimap.js';
import { JumpBottom, Step, WorkFold } from '../conversation/kit.js';
import { useThreadScroll, useDockHeight } from '../conversation/scroll.js';
import { bots, watchBots, refreshSessions, refreshOverview, loadMessages, sendToBot, toolLabel } from './store.js';
import { sessionTitle, sourceLabel, FoundRow } from './side.js';
import { BotSheet } from './sheet.js';
import { BotDialog } from './edit.js';

function Tools({ tools, live }) {
  if (!tools?.length) return null;
  const steps = tools.map((x, i) => html`<${Step} key=${i} icon=${x.failed ? 'alert' : 'tool'} live=${live && i === tools.length - 1 && !x.done} title=${x.preview}>
    ${toolLabel(x.name)}${x.preview && html`<span class="cv-meta mono"> ${x.preview}</span>`}</${Step}>`);
  if (live || tools.length < 3) return html`<div class="bot-tools">${steps}</div>`;
  return html`<${WorkFold} label=${t('bots.used_tools', { n: tools.length })}>${steps}</${WorkFold}>`;
}

function Message({ m, live }) {
  if (m.role === 'user') return html`<div class="msg-user"><div class="bubble">${m.text}</div></div>`;
  return html`<div class="msg-ai">
    <${Tools} tools=${m.tools} live=${live} />
    ${m.text ? html`<div class="md" dangerouslySetInnerHTML=${{ __html: md(m.text) }}></div>`
      : live && !m.tools?.length && html`<${Step} live since=${m.since}>${t('bots.thinking')}</${Step}>`}
    ${m.error && html`<p class="note warn" role="alert">${m.error}</p>`}
  </div>`;
}

function Composer({ bot, busy, onSend, onStop }) {
  const [text, setText] = useState('');
  const ta = useRef();
  useLayoutEffect(() => { const el = ta.current; if (!el) return; el.style.height = 'auto'; el.style.height = Math.min(el.scrollHeight, 240) + 'px'; }, [text]);
  const submit = () => { const v = text.trim(); if (!v || busy) return; onSend(v); setText(''); };
  return html`<div class="composer-wrap"><div class="composer">
    <textarea ref=${ta} rows="1" value=${text} placeholder=${t('bots.write_to', { name: bot.name })} aria-label=${t('chat.composer.message')}
      onInput=${e => setText(e.target.value)} onKeyDown=${e => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); submit(); } }}></textarea>
    <div class="composer-bar"><span class="bot-via muted">${t('bots.via', { engine: bots.get().kinds.find(k => k.id === bot.kind)?.label || bot.kind })}</span><span class="grow"></span>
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
  const abort = useRef(null);
  const box = useRef(), stick = useRef(true), col = useRef();
  const session = useStore(bots, s => (s.sessions[bot.id] || []).find(x => x.id === sid));
  useThreadScroll(box, stick, [items === null]);
  useDockHeight(col);
  useLayoutEffect(() => { const el = box.current; if (el && stick.current) el.scrollTop = el.scrollHeight; });
  useEffect(() => {
    if (abort.current) return; // la conversation vient d'être créée par l'envoi en cours
    setError('');
    if (!sid) { setItems([]); return; }
    setItems(null);
    let alive = true;
    loadMessages(bot.id, sid).then(m => alive && setItems(m)).catch(e => { if (alive) { setItems([]); setError(e.message); } });
    return () => { alive = false; };
  }, [bot.id, sid]);
  const toggleSheet = () => { const v = !sheet; setSheet(v); try { localStorage.setItem('loom.bots.sheet', v ? '1' : '0'); } catch (_) {} };

  const send = async text => {
    const ctl = new AbortController(); abort.current = ctl;
    stick.current = true; setBusy(true);
    const reply = { role: 'assistant', text: '', tools: [], since: Date.now() };
    setItems(x => [...(x || []), { role: 'user', text }, reply]);
    const patch = fn => setItems(x => { const next = [...x]; const last = { ...next[next.length - 1] }; fn(last); next[next.length - 1] = last; return next; });
    try {
      await sendToBot(bot.id, sid, text, ev => {
        if (ev.type === 'session' && ev.session) go('bots', bot.id, ev.session);
        else if (ev.type === 'delta') patch(m => { m.text += ev.text; });
        else if (ev.type === 'tool') patch(m => { m.tools = [...m.tools, { name: ev.name, preview: ev.preview }]; });
        else if (ev.type === 'tool_done') patch(m => { const i = m.tools.map(x => x.name).lastIndexOf(ev.name); if (i >= 0) m.tools = m.tools.map((x, j) => j === i ? { ...x, done: true, failed: ev.failed } : x); });
        else if (ev.type === 'error') patch(m => { m.error = ev.text; });
      }, ctl.signal);
    } catch (e) {
      if (e.name !== 'AbortError') patch(m => { m.error = e.message; });
    } finally {
      abort.current = null; setBusy(false);
      refreshSessions(bot.id); refreshOverview(bot.id);
    }
  };
  const stop = () => { abort.current?.abort(); };

  const title = session ? sessionTitle(session) : sid ? '' : t('bots.new_conversation');
  const online = bot.status?.online;
  return html`<div class="view chat-view bot-chat">
    <div class="chat-col" ref=${col}>
      <header class=${cls('topbar bot-top', phone && 'phone-session-head')}>
        ${phone && html`<${BackButton} />`}
        <a class="bot-top-id" href=${'#/bots/' + encodeURIComponent(bot.id)} title=${t('bots.new_conversation')}>
          <${BotAvatar} seed=${bot.avatar?.seed} glyph=${bot.avatar?.glyph} size=${28} class=${cls(!online && 'off')} />
          <span><b>${bot.name}</b><small>${title}${session?.source ? ' · ' + sourceLabel(session.source) : ''}</small></span></a>
        <span class="grow"></span>
        <button class=${cls('icon-btn', sheet && 'on')} aria-label=${t('bots.sheet')} title=${t('bots.sheet')} onClick=${toggleSheet}><${Icon} n=${phone ? 'more' : 'panel'} /></button>
      </header>
      <div class="cv-wrap">${!phone && items?.length > 2 && html`<${Minimap} scroller=${box} />`}
        <div class="thread" ref=${box}>
          ${items === null ? html`<div class="thread-in"><div class="skeleton" style="height:44px;width:46%;margin-left:auto"></div><div class="skeleton" style="height:16px;width:80%;margin-top:26px"></div></div>`
            : !items.length ? html`<div class="welcome anim-rise"><div class="welcome-in bot-welcome">
                <${BotAvatar} seed=${bot.avatar?.seed} glyph=${bot.avatar?.glyph} size=${72} />
                <h1>${bot.name}</h1><p>${error || bot.role || t('bots.welcome')}</p></div></div>`
            : html`<div class="thread-in">${items.map((m, i) => html`<${Message} key=${i} m=${m} live=${busy && i === items.length - 1} />`)}</div>`}
        </div><${JumpBottom} scroller=${box} watch=${items?.length || 0} /></div>
      <${Composer} bot=${bot} busy=${busy} onSend=${send} onStop=${stop} />
    </div>
    ${!phone && html`<aside class=${cls('insp bot-insp', sheet && 'open')} aria-hidden=${String(!sheet)}><div class="insp-in">
      <header class="insp-head"><b class="insp-title">${t('bots.sheet')}</b><span class="grow"></span><button class="icon-btn" aria-label=${t('inspector.inspector.fermer_le_panneau')} onClick=${toggleSheet}><${Icon} n="close" /></button></header>
      <div class="insp-scroll">${sheet && html`<${BotSheet} bot=${bot} />`}</div></div></aside>`}
    ${phone && sheet && html`<div class="bot-phone-sheet"><${BotSheet} bot=${bot} /></div>`}
  </div>`;
}

function BotCard({ b }) {
  const st = b.status || {};
  const kind = bots.get().kinds.find(k => k.id === b.kind);
  return html`<a class="card bot-card" href=${'#/bots/' + encodeURIComponent(b.id)}>
    <${BotAvatar} seed=${b.avatar?.seed} glyph=${b.avatar?.glyph} size=${44} class=${cls(!st.online && 'off')} />
    <span class="bot-card-t"><b>${b.name}</b>
      <small>${b.role || kind?.label || b.kind}</small>
      <small class="muted">${st.online ? [t('bots.online'), ...(st.channels || []).filter(c => c.state === 'connected').map(c => c.name.charAt(0).toUpperCase() + c.name.slice(1))].join(' · ') : (st.error || t('bots.offline'))}</small></span>
    ${st.active_runs > 0 && html`<span class="loom-pulse" aria-hidden="true"><i></i><i></i><i></i><i></i></span>`}
  </a>`;
}

function BotsHome({ phone }) {
  const { list, loaded, kinds, adding, found } = useStore(bots, s => ({ list: s.list, loaded: s.loaded, kinds: s.kinds, adding: s.adding, found: s.found }));
  const setAdding = v => bots.set({ adding: v });
  return html`<div class="view page"><div class="page-in bot-home">
    <div class="page-head"><div>${!phone && html`<h1>${t('bots.title')}</h1>`}<p>${t('bots.lead')}</p></div>
      <button class="btn primary" onClick=${() => setAdding(true)}><${Icon} n="plus" />${t('bots.add')}</button></div>
    ${!loaded ? html`<div class="skeleton" style="height:72px"></div>`
      : list.length ? html`<div class="bot-cards">${list.map(b => html`<${BotCard} key=${b.id} b=${b} />`)}</div>`
      : html`<${Empty} icon="bot" title=${t('bots.empty_title')} text=${t('bots.empty_text')}><button class="btn primary" onClick=${() => setAdding(true)}><${Icon} n="plus" />${t('bots.add')}</button></${Empty}>`}
    ${found.length > 0 && html`<section class="set-group"><h3>${t('bots.found_title')}</h3><p class="note">${t('bots.found_note')}</p><div class="card bot-found-list">${found.map(f => html`<${FoundRow} key=${f.machine + f.profile} f=${f} />`)}</div></section>`}
    ${kinds.length > 0 && html`<section class="set-group"><h3>${t('bots.kinds')}</h3><div class="card">${kinds.map(k => html`<div class="set-line" key=${k.id}>
      <div class="set-l"><span class="set-label"><span>${k.label}</span><small>${t('bots.kind_hint', { port: k.default_port })}</small></span></div>
      <div class="set-c">${k.docs && html`<a class="btn sm" href=${k.docs} target="_blank" rel="noopener">${t('bots.docs')}</a>`}</div></div>`)}</div></section>`}
    ${adding && html`<${BotDialog} onClose=${b => { setAdding(false); if (b) go('bots', b.id); }} />`}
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
  return html`<${BotChat} key=${bot.id} bot=${bot} sid=${route.id || ''} phone=${phone} />`;
}

