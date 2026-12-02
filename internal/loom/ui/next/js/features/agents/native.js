import { html, useEffect, useMemo, useRef, useState, useStore, cls } from '../../core/lib.js';
import { upload } from '../conversation/upload.js';
import {
  nativeSessions, refreshNative, nativeRoute as routeKey, nativeBase as baseFor,
  nativeCliLabel, nativeUuid, takePendingNativePrompt,
} from './native-store.js';
import { get, post, request } from '../../core/api.js';
import { go } from '../../core/state.js';
import { t, locale } from '../../core/i18n.js';
import { isPhone, usePhone } from '../../core/viewport.js';
import { BackButton } from '../../app/phone-nav.js';
import { Icon } from '../../ui/icons.js';
import { Menu } from '../../ui/controls.js';
import { Drawer } from '../../ui/drawer.js';
import { confirm, prompt, toast } from '../../ui/dialog.js';
import { JumpBottom, Step } from '../conversation/kit.js';
import { openTerminalWith, TermView } from '../terminals/page.js';
import { ConversationItem } from './native-conversation.js';
import { conversationRows, localCommands, slashMatches } from './native-events.js';
import { NativeInspector } from './native-inspector.js';
import { CliMark, NativeNewStudio } from './new-session.js';
import { projectOf } from './store.js';
import { ago } from './rail.js';

const localBase = baseFor('local');
const PAGE_SIZE = 8;

export function NativeAgents({ id: path = '' }) {
  const marker = path.lastIndexOf('~');
  const target = marker < 0 ? 'local' : path.slice(0, marker);
  const id = marker < 0 ? path : path.slice(marker + 1);
  const observed = useStore(nativeSessions, state => id && state.rows.find(row => row.id === path));
  if (id) return html`<${NativeThread} key=${path} id=${id} target=${target} session=${observed} />`;
  return html`<${NativeNewStudio} initialTarget=${target} />`;
}

export function NativeOverview({ phone }) {
  const [inventory, setInventory] = useState(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const [imported, setImported] = useState(null);
  const [anchor, setAnchor] = useState(null);
  const transcriptInput = useRef(null);
  const allRows = useStore(nativeSessions, s => s.rows);
  const loaded = useStore(nativeSessions, s => s.loaded);

  const reload = () => get(localBase).then(r => {
    const profiles = Array.isArray(r?.profiles) ? r.profiles : [];
    const sessions = Array.isArray(r?.sessions) ? r.sessions : [];
    const targets = Array.isArray(r?.targets) ? r.targets : [];
    setInventory({ ...(r && typeof r === 'object' ? r : {}), profiles, sessions, targets });
    setError('');
  }).catch(e => setError(e.message));

  useEffect(() => { reload(); refreshNative().catch(() => {}); }, []);

  async function importTranscript(file) {
    if (!file || busy) return;
    setBusy(true); setError(''); setImported(null);
    try {
      const response = await request(localBase + '/transcript', { method: 'POST', headers: { 'Content-Type': 'application/x-ndjson' }, body: file, timeout: 120000 });
      const result = await response.json();
      if (!response.ok) throw Error(result.error);
      setImported(result);
      await reload();
      refreshNative().catch(() => {});
    } catch (e) { setError(e.message); } finally {
      setBusy(false);
      if (transcriptInput.current) transcriptInput.current.value = '';
    }
  }

  const sessions = useMemo(() => {
    const list = allRows.length ? allRows : (inventory?.sessions || []);
    return [...list].sort((a, b) => (b.updated || b.created || 0) - (a.updated || a.created || 0));
  }, [allRows, inventory]);

  const profiles = (inventory?.profiles || []).filter(p => p.id !== 'shell');
  const activeCounts = useMemo(() => {
    const map = new Map();
    for (const s of sessions) {
      if (s.live || s.state === 'ready' || s.state === 'working' || s.state === 'starting') {
        map.set(s.provider, (map.get(s.provider) || 0) + 1);
      }
    }
    return map;
  }, [sessions]);

  const liveCount = sessions.filter(s => s.live || ['ready', 'working', 'starting'].includes(s.state)).length;
  const targetsCount = inventory?.targets?.length || 0;
  const metaParts = [
    inventory?.available ? t('native.ready') : inventory ? t('native.no_tmux') : t('agents.conn.connecting'),
    t('mobile.active_agents', { n: liveCount }),
    ...(targetsCount > 0 ? [`${targetsCount} node${targetsCount > 1 ? 's' : ''}`] : []),
  ];

  return html`<div class="cm-scroll"><div class="cm-cc">
    <section class="cm-server">
      <i class=${cls('dot', inventory?.available ? 'green' : 'amber')}></i>
      <div class="cm-server-info">
        <b>${t('native.title')}</b>
        <small>${metaParts.join(' · ')}</small>
      </div>
      <div class="cm-server-actions">
        <input type="file" hidden ref=${transcriptInput} accept=".jsonl,.ndjson" onChange=${e => importTranscript(e.target.files[0])} />
        ${!phone && html`<button type="button" class="btn sm" disabled=${busy} onClick=${() => transcriptInput.current?.click()}>${t('native.import_jsonl')}</button>`}
        <a class="btn sm primary" href="#/agents/new"><${Icon} n="plus" /><span>${t('native.create')}</span></a>
        <button type="button" class="icon-btn" aria-label=${t('agents.admin.server_menu')} aria-haspopup="menu" aria-expanded=${!!anchor} onClick=${e => setAnchor(e.currentTarget)}><${Icon} n="more" /></button>
      </div>
      ${anchor && html`<${Menu} anchor=${anchor} onClose=${() => setAnchor(null)} items=${[
        ...(!phone ? [{ label: t('agents.nav.grid'), icon: 'grid', run: () => go('agents', 'grid') }] : []),
        ...(phone ? [{ label: t('native.import_jsonl'), icon: 'upload', run: () => transcriptInput.current?.click() }] : []),
        { label: t('agents.nav.settings'), icon: 'settings', run: () => go('agents', 'settings') },
        { label: t('native.legacy_settings'), icon: 'plug', run: () => go('agents', 'settings', 'legacy') },
      ]} />`}
    </section>

    ${error && html`<p role="alert" class="msg-err">${error}</p>`}
    ${imported && html`<div class="cm-banner" role="status">
      <span>${t('native.import_result', { events: imported.events, unsupported: imported.unsupported })}</span>
      <a class="btn sm" href=${'#/agents/native/' + encodeURIComponent(imported.session.id)}>${t('native.open')}</a>
    </div>`}

    <section class="cm-cc-sec">
      <h2>${t('agents.cc.board')}</h2>
      ${sessions.length ? html`<ul class="cm-session-list" id="cm-live-sessions">
        ${(expanded ? sessions : sessions.slice(0, PAGE_SIZE)).map(s => {
          const st = s.state || (s.live ? 'ready' : 'stopped');
          const working = st === 'working' || st === 'starting';
          const actTime = s.updated || s.created;
          return html`<li key=${s.id} class=${cls('cm-session-row', 'st-' + st)}>
            <button class="cm-session-open" type="button" onClick=${() => go('agents', 'native', s.id)}>
              <${CliMark} mode=${s.provider} size="sm" />
              <span class="cm-session-title">
                <b class=${cls('trunc', working && 'shimmer-text')} title=${s.name || nativeCliLabel(s.provider)}>${s.name || nativeCliLabel(s.provider)}</b>
                ${s.dir && html`<small class="trunc" title=${s.dir}>${projectOf(s.dir)}${s.target && s.target !== 'local' ? ' · ' + s.target : ''}</small>`}
              </span>
              <span class="cm-session-meta">
                <span class="cm-cc-state">${working && html`<span class="loom-pulse" aria-hidden="true"><i></i><i></i><i></i><i></i></span>`}<span class=${cls(working && 'shimmer-text')}>${t(`native.${st}`)}</span></span>
                ${actTime && html`<time datetime=${new Date(actTime).toISOString()} title=${new Date(actTime).toLocaleString(locale())}>${ago(actTime)}</time>`}
              </span>
            </button>
          </li>`;
        })}
      </ul>` : html`<p class="cm-admin-empty">${loaded || inventory ? t('agents.rail.empty') : t('agents.conn.connecting')}</p>`}
      ${sessions.length > PAGE_SIZE && html`<button class="btn sm cm-more" aria-controls="cm-live-sessions"
        aria-expanded=${expanded} onClick=${() => setExpanded(!expanded)}>${expanded ? t('agents.cc.less') : t('agents.cc.more')}</button>`}
    </section>

    <section class="cm-cc-sec">
      <h2>${t('agents.admin.harness')}</h2>
      ${!profiles.length ? html`<p class="cm-admin-empty">${inventory ? t('agents.admin.no_registry') : t('agents.conn.connecting')}</p>`
        : phone ? html`<ul class="cm-harness-list">${profiles.map(p => {
          const count = activeCounts.get(p.id) || 0;
          return html`<li key=${p.id}>
            <span class="cm-harness-name"><${CliMark} mode=${p.id} size="sm" /><span>${nativeCliLabel(p.id)}</span></span>
            <span class="cm-harness-active">${p.available ? (count > 0 ? t('mobile.active_agents', { n: count }) : p.conversation ? t('native.conversation') : t('native.terminal')) : t('agents.new.not_installed')}</span>
          </li>`;
        })}</ul>`
        : html`<table class="cm-harness"><thead><tr>
          <th scope="col">${t('agents.admin.harness')}</th>
          <th scope="col" class="cm-harness-count">${t('agents.admin.active_sessions')}</th>
          <th scope="col" class="cm-harness-action">${t('agents.admin.installation')}</th>
        </tr></thead><tbody>${profiles.map(p => html`<tr key=${p.id}>
          <th scope="row"><span class="cm-harness-name"><${CliMark} mode=${p.id} size="sm" /><span>${nativeCliLabel(p.id)}</span></span></th>
          <td class="cm-harness-count">${activeCounts.get(p.id) || 0}</td>
          <td class="cm-harness-action">${p.available ? (p.conversation ? `${t('agents.caps.installed')} · ${t('native.conversation')}` : `${t('agents.caps.installed')} · ${t('native.terminal')}`) : t('agents.new.not_installed')}</td>
        </tr>`)}</tbody></table>`}
    </section>
  </div></div>`;
}

export function NativeThread({ id, session: sessionProp, target, compact = false }) {
  const narrowView = usePhone();
  const [meta, setMeta] = useState(null);
  const [terminal, setTerminal] = useState(null);
  const [insp, setInspState] = useState(() => {
    if (compact) return false;
    try { return !narrowView && innerWidth > 1180 && localStorage.getItem('loom.codeman.inspOpen') !== '0'; } catch { return false; }
  });
  const [events, setEvents] = useState([]);
  const [live, setLive] = useState(false);
  const [error, setError] = useState('');
  const [draft, setDraft] = useState('');
  const [busy, setBusy] = useState(false);
  const [menu, setMenu] = useState('');
  const [files, setFiles] = useState([]);
  const [over, setOver] = useState(false);
  const picker = useRef(null);
  const sendRetry = useRef(null);
  const scroller = useRef(null);
  const end = useRef(null);
  const follow = useRef(true);
  const composer = useRef(null);
  const sentPending = useRef(false);

  const routeId = routeKey(target, id);
  const endpoint = baseFor(target) + '/' + encodeURIComponent(id);
  const session = sessionProp || meta;

  const setInsp = v => {
    setInspState(v);
    if (!isPhone()) try { localStorage.setItem('loom.codeman.inspOpen', v ? '1' : '0'); } catch {}
  };

  useEffect(() => {
    if (sessionProp) return;
    let active = true;
    get(endpoint + '?metadata=1').then(data => { if (active && data?.id) setMeta(data); }).catch(() => {});
    return () => { active = false; };
  }, [endpoint, sessionProp]);

  useEffect(() => {
    let active = true, cursor = 0, timer;
    const controller = new AbortController();
    async function read() {
      let delay = 850;
      try {
        const page = await get(endpoint + '?cursor=' + cursor, { signal: controller.signal });
        if (!active) return;
        setLive(page.live);
        cursor = page.cursor;
        if (page.events?.length) setEvents(prev => prev.concat(page.events));
        if (page.more) delay = 0;
      } catch (e) { if (active) setError(e.message); delay = 2500; }
      if (active) timer = setTimeout(read, delay);
    }
    read();
    return () => { active = false; controller.abort(); clearTimeout(timer); };
  }, [endpoint]);

  useEffect(() => {
    if (follow.current) end.current?.scrollIntoView({ block: 'nearest' });
  }, [events]);

  useEffect(() => {
    const el = composer.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = Math.min(narrowView ? 140 : Math.round(innerHeight * 0.35), el.scrollHeight) + 'px';
  }, [draft, narrowView]);

  const { rows, pending } = useMemo(() => conversationRows(events), [events]);
  const status = live ? events.findLast(e => e.kind === 'state')?.key || 'starting' : 'stopped';
  const models = events.findLast(e => e.kind === 'models')?.options || [];
  const model = events.findLast(e => e.kind === 'model')?.text || '';
  const usage = events.findLast(e => e.kind === 'usage')?.text || '';
  const settingsMap = useMemo(() => {
    const map = {};
    for (const e of events) {
      if (e.kind === 'setting' && e.key) map[e.key] = e;
    }
    return map;
  }, [events]);

  // Auto-deliver any first prompt queued from NativeNewStudio once the CLI is ready.
  useEffect(() => {
    if (sentPending.current || status !== 'ready' || !live) return;
    const queued = takePendingNativePrompt(routeId);
    if (!queued) return;
    sentPending.current = true;
    const text = queued.text || '';
    const queuedFiles = Array.isArray(queued.files) && queued.files.length ? queued.files : undefined;
    post(endpoint, { id: nativeUuid(), kind: 'send', text, files: queuedFiles })
      .then(r => { if (!r.ok) throw Error(r.error); refreshNative().catch(() => {}); })
      .catch(e => { setError(e.message); if (text) setDraft(text); });
  }, [status, live, routeId, endpoint]);

  async function act(kind, text = '', key = '', values) {
    if (busy) return;
    setBusy(true); setError('');
    try {
      let attachment;
      if (kind === 'terminal') {
        const spec = await get(endpoint + '?attach=1');
        const list = await get('/api/terminals');
        attachment = list.terminals?.find(x => x.running && x.target === target && x.command === spec.command);
        if (!attachment) attachment = await openTerminalWith({ target, dir: spec.dir, command: spec.command, title: session?.provider }, undefined, false);
        if (!attachment) return false;
      }
      const paths = kind === 'send' ? files.map(f => f.path) : undefined;
      const signature = JSON.stringify([kind, text, key, values, paths]);
      if (sendRetry.current?.signature !== signature) sendRetry.current = { signature, id: nativeUuid() };
      const r = await post(endpoint, { id: sendRetry.current.id, kind, text, key, values, files: paths });
      if (!r.ok) throw Error(r.error);
      sendRetry.current = null;
      refreshNative().catch(() => {});
      if (kind === 'send') { setDraft(''); setFiles([]); }
      if (kind === 'terminal') setTerminal(attachment);
      return true;
    } catch (e) { setError(e.message); return false; } finally { setBusy(false); }
  }

  async function attach(list) {
    if (busy || target !== 'local') return;
    setBusy(true);
    try {
      for (const file of [...list].slice(0, 16 - files.length)) {
        const item = await upload(file);
        setFiles(prev => [...prev, item]);
      }
    } catch (e) { setError(e.message); } finally {
      setBusy(false);
      if (picker.current) picker.current.value = '';
    }
  }

  const rename = async () => {
    const next = await prompt(t('agents.session.rename'), { value: session?.name || '' });
    if (next && next !== session?.name) {
      post(endpoint, { kind: 'rename', text: next }).then(r => {
        if (!r.ok) throw Error(r.error);
        if (meta) setMeta({ ...meta, name: next });
        refreshNative().catch(() => {});
      }).catch(e => toast(e.message, 'err'));
    }
  };
  const togglePin = () => {
    const kind = session?.pinned ? 'unpin' : 'pin';
    post(endpoint, { kind }).then(r => {
      if (!r.ok) throw Error(r.error);
      if (meta) setMeta({ ...meta, pinned: kind === 'pin' });
      refreshNative().catch(() => {});
    }).catch(e => toast(e.message, 'err'));
  };
  const closeSession = async () => {
    if (await confirm(t('native.close'), '', { danger: true })) act('close');
  };
  const toggleTerminal = () => terminal ? setTerminal(null) : act('terminal');

  const providerCommands = events.findLast(e => e.kind === 'commands')?.options || [];
  const local = localCommands.filter(c => c === '/model' ? models.length : c === '/effort' || c === '/permissions' ? !!settingsMap[c.slice(1)] : true);
  const external = providerCommands.filter(o => !localCommands.includes(o.id));
  const commands = [...local, ...external.map(o => o.id)];
  const slashItems = menu === '/help' ? commands : draft.startsWith('/') ? slashMatches(draft, commands) : [];

  function command(cmd) {
    if (external.some(o => o.id === cmd)) {
      setMenu(''); setDraft(cmd + ' '); composer.current?.focus(); return;
    }
    setDraft('');
    if (cmd === '/terminal') return act('terminal');
    if (cmd === '/stop') return act('interrupt');
    setMenu(cmd);
  }

  function submit(e) {
    e?.preventDefault();
    if (draft.startsWith('/')) {
      if (local.includes(draft.trim())) { command(draft.trim()); return; }
      if (!external.some(o => o.id === draft.trim().split(/\s+/, 1)[0])) { setMenu('/help'); return; }
    }
    if (draft.trim() && status === 'ready') act('send', draft);
  }

  const setting = menu.startsWith('/') ? settingsMap[menu.slice(1)] : null;
  const visible = rows.filter(e => !['identity', 'models', 'state', 'model', 'setting', 'commands', 'usage'].includes(e.kind));
  const working = status === 'working' || status === 'starting';
  const provider = session?.provider || 'claude';
  const cliName = nativeCliLabel(provider);
  const title = session?.name || cliName;
  const canSend = !busy && !!draft.trim() && (status === 'ready' || draft.startsWith('/'));
  const dnd = {
    onDragOver: e => { if (target === 'local' && e.dataTransfer?.types?.includes('Files')) { e.preventDefault(); setOver(true); } },
    onDragLeave: e => { if (!e.currentTarget.contains(e.relatedTarget)) setOver(false); },
    onDrop: e => { setOver(false); if (target === 'local' && e.dataTransfer?.files?.length) { e.preventDefault(); attach(e.dataTransfer.files); } },
  };

  const inspectorProps = {
    id, routeId, target, session, status, live, busy,
    model, models, settings: settingsMap, usage, terminal,
    open: insp, onClose: () => setInsp(false), narrowView,
    onToggleTerminal: toggleTerminal, onAct: act,
    onRename: rename, onTogglePin: togglePin, onCloseSession: closeSession,
  };

  return html`<div class=${cls('cm-pane native-thread', insp && !narrowView && 'with-insp')}>
    <div class="cm-main">
      ${narrowView ? html`<header class="cm-sh phone-session-head">
        <${BackButton} />
        <div class="phone-agent-title">
          <span><${CliMark} mode=${provider} size="xs" /><b class=${cls('trunc', working && 'shimmer-text')}>${title}</b></span>
          <small role="status" class=${cls('st-' + status, working && 'shimmer-text')}>${working && html`<span class="loom-pulse" aria-hidden="true"><i></i><i></i><i></i><i></i></span>`}<span class="trunc">${[t(`native.${status}`), model, session?.dir && projectOf(session.dir)].filter(Boolean).join(' · ')}</span></small>
        </div>
        <button type="button" class="icon-btn" disabled=${busy || !live || status === 'working'} aria-label=${terminal ? t('agents.view.chat') : t('native.terminal')} onClick=${toggleTerminal}><${Icon} n=${terminal ? 'chat' : 'terminal'} /></button>
        <button type="button" class=${cls('icon-btn', insp && 'on')} aria-label=${t('agents.insp.title')} aria-expanded=${String(insp)} onClick=${() => setInsp(!insp)}><${Icon} n="more" /></button>
      </header>`
      : html`<header class="cm-sh">
        <span class="cm-sh-cli"><${CliMark} mode=${provider} size="sm" /><b>${cliName}</b>${model && html`<span class="muted">${model}</span>`}</span>
        <span class="cm-sh-sep" aria-hidden="true">/</span>
        <button type="button" class="btn sm cm-sh-name" onClick=${rename} title=${t('agents.session.rename')}><span class="trunc">${title}</span></button>
        ${session?.dir && html`<span class="cm-sh-branch mono trunc" title=${session.dir}>${projectOf(session.dir)}</span>`}
        <span class="grow"></span>
        <span role="status" class=${cls('cm-sh-state', 'st-' + status)}>${working && html`<span class="loom-pulse" aria-hidden="true"><i></i><i></i><i></i><i></i></span>`}<span class=${cls(working && 'shimmer-text')}>${t(`native.${status}`)}</span></span>
        <button type="button" class="btn sm" disabled=${busy || !live || status === 'working'} onClick=${toggleTerminal}>
          <${Icon} n=${terminal ? 'chat' : 'terminal'} /><span>${terminal ? t('agents.view.chat') : t('native.terminal')}</span>
        </button>
        ${!compact && html`<button type="button" class=${cls('icon-btn', insp && 'on')} aria-label=${t('agents.insp.title')} title=${t('agents.insp.title')} aria-pressed=${String(!!insp)} onClick=${() => setInsp(!insp)}><${Icon} n="panel" /></button>`}
      </header>`}

      ${terminal ? html`<div class="cm-body v-term"><div class="cm-term-wrap">
        <${TermView} t=${terminal} machineName=${target} phone=${narrowView} onExit=${() => setTerminal(null)} />
      </div></div>`
      : html`<div class="cm-body v-chat"><div class=${cls('cm-conv', compact && 'compact')}>
        <div class="cv-wrap">
          <div class="thread native-log" ref=${scroller} onScroll=${e => { const el = e.currentTarget; follow.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80; }}>
            <div class="thread-in">
              ${visible.length === 0 && !error && html`<div class="cm-conv-empty"><p>${working ? t('agents.conv.empty_starting', { cli: cliName }) : t('agents.conv.empty', { cli: cliName })}</p></div>`}
              ${visible.map((row, i) => html`<${ConversationItem} key=${i} item=${row} active=${live && pending.has(row.key)} busy=${busy} answer=${(key, value, values) => act('answer', value, key, values)} />`)}
              ${status === 'working' && pending.size === 0 && html`<div class="cv-turn msg-ai"><${Step} live>${t('conv.working')}</${Step}></div>`}
              <div ref=${end}></div>
            </div>
          </div>
          <${JumpBottom} scroller=${scroller} watch=${visible.length} />
        </div>

        <div class=${cls('composer-wrap cm-composer cv-comp', compact && 'compact', narrowView && 'phone-composer')} ...${dnd}>
          <div class="cv-stack">
            ${error && html`<p role="alert" class="msg-err">${error}</p>`}
            ${!live && events.some(e => e.kind === 'identity') && html`<div class="native-resume-bar">
              <span class="muted">${t('native.stopped')}</span>
              <button type="button" class="btn sm primary" disabled=${busy} onClick=${() => act('resume')}><${Icon} n="play" /><span>${t('native.resume')}</span></button>
            </div>`}
            ${slashItems.length > 0 && html`<div class="native-slash-pop" role="listbox" aria-label=${t('native.commands')}>
              ${slashItems.map(cmd => {
                const desc = external.find(o => o.id === cmd)?.label || '';
                return html`<button type="button" key=${cmd} class="native-slash-row" aria-label=${cmd} title=${desc} onClick=${() => command(cmd)}>
                  <span class="mono native-slash-cmd">${cmd}</span>
                  ${desc && html`<small class="native-slash-desc">${desc}</small>`}
                </button>`;
              })}
            </div>`}
            ${setting && menu !== '/model' && html`<div class="native-setting-bar">
              <label><span>${t(`native.${setting.key}`)}</span>
                <select class="input sm" value=${setting.text} disabled=${busy || status !== 'ready'} onChange=${async e => { if (await act(setting.key, e.target.value)) setMenu(''); }}>
                  ${setting.options.map(o => html`<option value=${o.id}>${o.label}</option>`)}
                </select>
              </label>
              <button type="button" class="icon-btn" aria-label=${t('agents.cancel')} onClick=${() => setMenu('')}><${Icon} n="close" /></button>
            </div>`}
            ${menu === '/model' && html`<div class="native-setting-bar">
              <label><span>${t('native.model')}</span>
                <select class="input sm" aria-label=${t('native.model')} disabled=${busy || status !== 'ready' || !models.length} onChange=${async e => { if (await act('model', e.target.value)) setMenu(''); }}>
                  <option value="">${model || t('native.model')}</option>
                  ${models.map(o => html`<option value=${o.id}>${o.label}</option>`)}
                </select>
              </label>
              <button type="button" class="icon-btn" aria-label=${t('agents.cancel')} onClick=${() => setMenu('')}><${Icon} n="close" /></button>
            </div>`}

            <form class=${cls('composer', over && 'drop-on')} onSubmit=${submit}>
              ${files.length > 0 && html`<div class="cm-attach">${files.map(f => html`<span key=${f.path || f.name} class="cm-att" title=${f.name}>
                <${Icon} n="file" /><span class="trunc">${f.name}</span>
                <button type="button" class="cm-att-x" aria-label=${t('native.remove_file')} onClick=${() => setFiles(prev => prev.filter(x => x !== f))}><${Icon} n="close" /></button>
              </span>`)}</div>`}
              <input type="file" multiple hidden ref=${picker} onChange=${e => attach(e.target.files)} />
              <textarea ref=${composer} rows="1" aria-label=${t('native.prompt')} placeholder=${t('agents.composer.placeholder', { cli: cliName })} value=${draft}
                onInput=${e => { setDraft(e.target.value); setMenu(''); }}
                onKeyDown=${e => {
                  if (e.key === 'Escape' && menu) { e.preventDefault(); setMenu(''); return; }
                  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) submit(e);
                }}></textarea>
              <div class="composer-bar">
                <button type="button" class="icon-btn" disabled=${busy || !live || target !== 'local'} aria-label=${t('native.attach')} title=${t('native.attach')} onClick=${() => picker.current?.click()}><${Icon} n="plus" /></button>
                <button type="button" class=${cls('icon-btn', menu && 'on')} aria-label=${t('native.commands')} title=${t('native.commands')} onClick=${() => setMenu(menu ? '' : '/help')}><span class="mono">/</span></button>
                ${models.length > 0 && !narrowView && html`<button type="button" class="cv-chip native-chip-btn" title=${t('native.model')} onClick=${() => setMenu(menu === '/model' ? '' : '/model')}>${model || t('native.model')}</button>`}
                <span class="grow"></span>
                ${status === 'working'
                  ? html`<button type="button" class="send stop" disabled=${busy} aria-label=${t('native.stop')} title=${t('native.stop')} onClick=${() => act('interrupt')}><${Icon} n="stop" /></button>`
                  : html`<button type="submit" class="send cm-send" disabled=${!canSend} aria-label=${t('native.send')} title=${t('native.send')}><${Icon} n="arrowUp" /></button>`}
              </div>
            </form>
            ${!narrowView && html`<div class="cv-hint"><span><kbd>${t('conv.key_enter')}</kbd> ${t('conv.send')}</span><span><kbd>${t('conv.key_shift_enter')}</kbd> ${t('conv.newline')}</span><span><kbd>/</kbd> ${t('native.commands')}</span></div>`}
          </div>
        </div>
      </div></div>`}
    </div>
    ${!compact && (narrowView
      ? (insp && html`<${Drawer} title=${t('agents.insp.title')} onClose=${() => setInsp(false)}><${NativeInspector} ...${inspectorProps} open=${true} /></${Drawer}>`)
      : html`<${NativeInspector} ...${inspectorProps} />`)}
  </div>`;
}
