import { html, useState, useRef, useEffect, useLayoutEffect } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { get, post } from '../../core/api.js';
import { Icon } from '../../ui/icons.js';
import { copyText } from '../../ui/clipboard.js';
import { toast } from '../../ui/dialog.js';
import { useOrchestrationLive } from '../agents/orchestration.js';
import { matchRenderer } from './renderers.js';
import { appPath, fileQuery } from './navigation.js';
import { Popover } from '../../ui/controls.js';
import { arrange, mergeMentions, previewKey, loadUserPrefs, saveUserPrefs, touchPref, closePref, closeAllPref, clearHistoryPref } from './deck.js';

const identity = item => JSON.stringify([item.kind, item.target || '', item.port || 0, item.path || '']);
const file = (path, target) => ({ kind: 'file', path, target });
const title = item => item.label || (item.kind === 'port' ? ':' + item.port : item.path.split('/').pop());

function RenderItem(props) {
  const [loaded, setView] = useState(null), [error, setError] = useState('');
  useEffect(() => {
    let active = true;
    props.renderer.load().then(View => { if (active) setView(() => View); }).catch(e => { if (active) setError(e.message); });
    return () => { active = false; };
  }, [props.renderer]);
  const View = loaded;
  return View ? html`<${View} ...${props} />` : html`<p class="up-status" role="status">${error || t('connections.mcp.loading')}</p>`;
}

function WebLauncher({ suggestion, onOpen, cancel }) {
  const [target, setTarget] = useState(suggestion.target || 'local'), [machines, setMachines] = useState([]);
  const [port, setPort] = useState(String(suggestion.port || '')), [ports, setPorts] = useState([]);
  const [path, setPath] = useState(suggestion.path || '/'), [busy, setBusy] = useState(false), [error, setError] = useState('');
  const live = useRef(true), submitting = useRef(false);
  useEffect(() => {
    live.current = true;
    get('/api/machines').then(r => { if (live.current) setMachines(r.machines || []); }).catch(() => {});
    return () => { live.current = false; };
  }, []);
  useEffect(() => {
    let active = true;
    setPorts([]);
    get('/api/previews/ports?target=' + encodeURIComponent(target)).then(r => { if (active) setPorts(r.ports || []); }).catch(() => {});
    return () => { active = false; };
  }, [target]);
  const machine = machines.find(m => m.id === target);
  const needsSSH = machine?.node_id && !machine.user;
  async function open(e) {
    e.preventDefault();
    if (submitting.current) return;
    const item = { kind: 'port', target, port: Number(port), path: appPath(path), label: suggestion.label };
    if (!item.path) { setError(t('preview.bad_path')); return; }
    submitting.current = true; setBusy(true);
    const r = await post('/api/previews', { action: 'open', target, port: item.port, path: item.path, consent: true });
    if (!live.current) return;
    submitting.current = false; setBusy(false);
    if (r.ok) onOpen(item, r);
    else setError(r.error);
  }
  return html`<form class="up-launch" onSubmit=${open}>
    <label class="field"><span>${t('workspaces.machine')}</span><select value=${target} onChange=${e => setTarget(e.currentTarget.value)}>
      <option value="local">${t('workspaces.local')}</option>${machines.map(m => html`<option key=${m.id} value=${m.id}>${m.name || m.host}</option>`)}
    </select></label>
    <label class="field"><span>${t('previews.port')}</span><input class="input" type="number" required min="1024" max="65535" value=${port} onInput=${e => setPort(e.currentTarget.value)} /></label>
    ${ports.length > 0 && html`<div class="up-toolbar" aria-label=${t('preview.ports')}>${ports.map(n => html`<button type="button" class="btn sm" key=${n} aria-pressed=${port === String(n)} onClick=${() => setPort(String(n))}>:${n}</button>`)}</div>`}
    <label class="field"><span>${t('preview.path')}</span><input class="input mono" value=${path} onInput=${e => setPath(e.currentTarget.value)} /></label>
    <p class="note">${t(needsSSH ? 'preview.ssh_needed' : 'previews.note')}</p>${error && html`<p role="alert">${error}</p>`}
    <div class="up-toolbar"><button class="btn primary" disabled=${busy || needsSSH}>${t('previews.open')}</button>
    <button class="btn" type="button" onClick=${cancel} disabled=${busy}>${t('ui.dialog.annuler')}</button></div></form>`;
}

function useSuggestions(id) {
  const [items, setItems] = useState([]);
  useOrchestrationLive();
  useEffect(() => {
    if (!id) return;
    let revision = 0;
    const load = async () => {
      const current = ++revision;
      try {
        const r = await get('/api/previews/session?session_id=' + encodeURIComponent(id));
        if (current === revision) setItems(r.previews || []);
      } catch { /* Keep the last list during reconnect. */ }
    };
    const event = e => { if (!e.detail || e.detail === id) load(); };
    window.addEventListener('loom:preview', event); load();
    return () => { revision++; window.removeEventListener('loom:preview', event); };
  }, [id]);
  return items;
}

function HistoryList({ entries, open, onReopen, onCloseAll, onClear }) {
  const [q, setQ] = useState('');
  const needle = q.trim().toLowerCase();
  const shown = needle ? entries.filter(e => (title(e.item) + ' ' + (e.item.path || '') + ' ' + (e.item.port || '')).toLowerCase().includes(needle)) : entries;
  return html`<div class="up-history">
    ${entries.length > 8 && html`<label class="search up-history-search"><${Icon} n="search" /><input type="search" aria-label=${t('preview.history_search')} placeholder=${t('preview.history_search')} value=${q} onInput=${e => setQ(e.currentTarget.value)} /></label>`}
    ${shown.length ? html`<ul class="up-history-list">${shown.map(e => html`<li key=${e.key}><button type="button" class="up-history-row" onClick=${() => onReopen(e)}
      title=${[e.item.target, e.item.kind === 'port' ? ':' + e.item.port + (e.item.path || '/') : e.item.path].filter(Boolean).join(' · ')}>
      <${Icon} n=${matchRenderer(e.item)?.icon || 'file'} /><span class="trunc">${title(e.item)}</span>
      <small class="muted trunc">${e.reason === 'closed' ? t('preview.history_closed') : e.item.kind === 'port' ? (e.item.path || '/') : dirOf(e.item.path)}</small>
    </button></li>`)}</ul>` : html`<p class="muted up-history-empty">${t(entries.length ? 'preview.history_none_match' : 'preview.history_empty')}</p>`}
    <div class="up-history-foot">
      ${open > 0 && html`<button type="button" class="btn sm" onClick=${onCloseAll}>${t('preview.close_all')}</button>`}
      ${entries.length > 0 && html`<button type="button" class="btn sm" onClick=${onClear}>${t('preview.history_clear')}</button>`}
    </div>
  </div>`;
}

const dirOf = path => { const i = (path || '').lastIndexOf('/'); return i > 0 ? path.slice(0, i) : ''; };

export function PreviewTab({ session, preview, onClose, onFile }) {
  const pushed = useSuggestions(session.id);
  const [picked, setPicked] = useState(null), [grant, setGrant] = useState(null);
  const [launcher, setLauncher] = useState(null), [full, setFull] = useState(false), [revision, refresh] = useState(0);
  const [target, setTarget] = useState(session.agent ? null : (session.target || 'local'));
  const [livePorts, setLivePorts] = useState([]);
  const [openingPort, setOpeningPort] = useState(0);
  const [pillScroll, setPillScroll] = useState({ left: false, right: false });
  const dialog = useRef(), expand = useRef(), pillsRef = useRef(), runningApps = useRef(new Map()), historyBtn = useRef();
  const [prefs, setPrefs] = useState(() => loadUserPrefs(session.id));
  const [historyOpen, setHistoryOpen] = useState(false);
  const updatePrefs = fn => setPrefs(p => { const next = fn(p); saveUserPrefs(session.id, next); return next; });

  useEffect(() => {
    let active = true;
    if (session.agent) {
      get('/api/machines/roles')
        .then(r => { if (active) setTarget(typeof r.roles?.codeman === 'string' ? r.roles.codeman : ''); })
        .catch(() => { if (active) setTarget(''); });
    }
    return () => { active = false; };
  }, [session.agent]);

  const resolvedTarget = target || '';
  const portTarget = resolvedTarget || 'local';

  useEffect(() => {
    let active = true;
    get('/api/previews/ports?target=' + encodeURIComponent(portTarget))
      .then(r => { if (active) setLivePorts(Array.isArray(r.ports) ? r.ports : []); })
      .catch(() => { if (active) setLivePorts([]); });
    return () => { active = false; };
  }, [portTarget, revision]);

  // Un lien de fichier ouvert depuis la conversation ou le terminal compte
  // comme une ouverture explicite : il passe en tête de la barre.
  const fileSelection = session.agent ? preview.recent : preview.active;
  useEffect(() => {
    if (!preview.active) return;
    setPicked(null); setLauncher(null); setGrant(null);
    updatePrefs(p => touchPref(p, file(preview.active)));
  }, [preview.active, fileSelection]);

  useLayoutEffect(() => {
    const el = dialog.current;
    if (!el) return;
    if (full) { el.close(); el.showModal(); }
    else if (!el.open) el.show();
    return () => el.close();
  }, [full]);

  function reduce() { setFull(false); requestAnimationFrame(() => expand.current?.focus()); }

  const normalizeItem = item => {
    if (!item) return null;
    if (item.explicitTarget) return item;
    if (item.kind === 'port') return { ...item, target: item.target || portTarget };
    return { ...item, target: item.target || resolvedTarget };
  };

  // Tout ce que la session a cité ou reçu d'un agent, rangé du plus récent au
  // plus ancien : la barre en garde dix, le reste va dans l'historique.
  const mentions = mergeMentions(preview.mentions || {}, [
    ...[...(preview.recent || []), ...(preview.detected || [])].map(p => ({ item: file(p), at: 1 })),
    ...pushed.map(p => ({ item: { ...p, explicitTarget: true }, at: p.at || 1 })),
  ]);
  const pickedKey = picked ? previewKey(picked.raw || picked) : '';
  const { open: openEntries, history } = arrange(mentions, prefs, pickedKey);
  // Une application ne s'affiche qu'une fois ouverte (ticket d'accès) : sans
  // choix explicite, on montre le fichier le plus récent.
  const fallback = preview.active ? file(preview.active) : openEntries.find(e => e.item.kind === 'file')?.item;
  const activeRaw = picked ? (picked.raw || picked) : fallback;
  const active = normalizeItem(activeRaw);
  const activeKey = activeRaw ? previewKey(activeRaw) : '';
  const activeAt = activeRaw && activeRaw.kind === 'file' ? (mentions[activeKey]?.at || 0) : 0;
  const items = new Map(openEntries.map(e => [e.key, e.item]));
  if (activeRaw && !items.has(activeKey) && !launcher) items.set(activeKey, activeRaw);

  useLayoutEffect(() => {
    const nav = pillsRef.current;
    if (!nav) return;
    const sync = () => {
      const left = nav.scrollLeft > 4;
      const right = nav.scrollLeft + nav.clientWidth < nav.scrollWidth - 4;
      setPillScroll(prev => (prev.left === left && prev.right === right ? prev : { left, right }));
    };
    sync();
    const cur = nav.querySelector('.cm-preview-pill.on');
    if (cur && typeof cur.scrollIntoView === 'function') cur.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    nav.addEventListener('scroll', sync, { passive: true });
    const ro = typeof ResizeObserver === 'function' ? new ResizeObserver(sync) : null;
    ro?.observe(nav);
    return () => { nav.removeEventListener('scroll', sync); ro?.disconnect(); };
  }, [items.size, active ? identity(active) : '', full]);

  const onPillsWheel = e => {
    const nav = pillsRef.current;
    if (!nav || nav.scrollWidth <= nav.clientWidth) return;
    if (Math.abs(e.deltaY) > Math.abs(e.deltaX)) {
      e.preventDefault();
      nav.scrollLeft += e.deltaY;
    }
  };
  const nudgePills = dir => {
    const nav = pillsRef.current;
    if (nav) nav.scrollBy({ left: dir * 180, behavior: 'smooth' });
  };

  async function select(rawItem, opened) {
    const item = normalizeItem(rawItem);
    if (item.kind === 'port') {
      const key = JSON.stringify([item.target, item.port]);
      if (opened) {
        runningApps.current.set(key, opened.preview);
        if (session.id) {
          post('/api/previews/session', { ...item, session_id: session.id }).then(result => {
            if (!result.ok) toast(result.error, 'err');
          });
        }
      } else {
        const info = runningApps.current.get(key);
        if (!info || info.expires * 1000 <= Date.now()) {
          const cleanPath = appPath(item.path || '/') || '/';
          setOpeningPort(item.port);
          const r = await post('/api/previews', { action: 'open', target: item.target, port: item.port, path: cleanPath, consent: true });
          setOpeningPort(0);
          if (!r.ok) { setLauncher(item); toast(r.error, 'err'); return; }
          runningApps.current.set(key, r.preview);
          if (session.id) {
            post('/api/previews/session', { ...item, path: cleanPath, session_id: session.id }).catch(() => {});
          }
          opened = r;
        } else {
          opened = { preview: info, url: info.origin + (appPath(item.path || '/') || '/') };
        }
      }
    }
    setLauncher(null); setGrant(opened || null);
    updatePrefs(p => touchPref(p, rawItem));
    if (item.kind === 'file' && !item.explicitTarget) onFile?.(item.path);
    setPicked({ ...item, raw: rawItem });
  }

  // Fermer un aperçu de la barre : il rejoint l'historique et ne revient que
  // s'il est cité de nouveau ou rouvert.
  async function dismiss(key) {
    if (key === activeKey) {
      if (grant && active?.kind === 'port') {
        post('/api/previews', { action: 'close', id: grant.preview.id }).catch(() => {});
        runningApps.current.delete(JSON.stringify([active.target, active.port]));
      }
      const next = openEntries.find(e => e.key !== key && e.item.kind === 'file');
      setGrant(null);
      setPicked(next ? { ...normalizeItem(next.item), raw: next.item } : null);
    }
    updatePrefs(p => closePref(p, key));
  }

  async function close() {
    if (grant && active?.kind === 'port') {
      const result = await post('/api/previews', { action: 'close', id: grant.preview.id });
      if (!result.ok) { toast(result.error, 'err'); return; }
      runningApps.current.delete(JSON.stringify([active.target, active.port]));
    }
    setGrant(null); setPicked(null); setFull(false); onClose();
  }

  const renderer = active && matchRenderer(active);
  const fileURL = path => '/api/files/raw?' + fileQuery(active, session, path);
  const waitingTarget = session.agent && target === null && active?.kind === 'file' && !active.explicitTarget && (!renderer?.readsText || active.path.startsWith('/'));
  // Codeman may run outside any paired machine. Relative text still uses its
  // official file-content endpoint. Never substitute the local binary file.
  const missingMachine = !waitingTarget && active?.kind === 'file' && !active.target &&
    (!renderer?.readsText || active.path.startsWith('/'));

  return html`<dialog ref=${dialog} aria-label=${t('agents.insp.preview')} class=${'cm-preview up-tab' + (full ? ' up-full' : '')}
    onCancel=${e => { e.preventDefault(); reduce(); }} onKeyDown=${e => { if (full && e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); reduce(); } }}>
    <div class="cm-preview-bar">
      ${items.size > 0 ? html`<div class="cm-preview-pills-wrap">
        ${pillScroll.left && html`<button type="button" class="cm-ptab-scroll left" tabIndex="-1" aria-hidden="true" onClick=${() => nudgePills(-1)}><${Icon} n="left" /></button>`}
        <div class="cm-preview-pills" ref=${pillsRef} onWheel=${onPillsWheel}>${[...items].map(([key, item]) => html`<span key=${key}
          class=${'cm-preview-pill' + (!launcher && key === activeKey ? ' on' : '')}><button type="button" class="cm-preview-pill-open"
          title=${[item.target, item.kind === 'port' ? ':' + item.port + (item.path || '/') : item.path].filter(Boolean).join(' · ')}
          aria-current=${!launcher && key === activeKey ? 'true' : undefined}
          disabled=${openingPort > 0 && item.kind === 'port' && openingPort === item.port}
          onClick=${() => select(item)}><${Icon} n=${matchRenderer(item)?.icon || 'file'} /><span class="trunc">${title(item)}</span></button><button type="button"
          class="cm-preview-pill-x" aria-label=${t('preview.close_one', { name: title(item) })} title=${t('preview.close_one', { name: title(item) })}
          onClick=${() => dismiss(key)}><${Icon} n="close" /></button></span>`)}</div>
        ${pillScroll.right && html`<button type="button" class="cm-ptab-scroll right" tabIndex="-1" aria-hidden="true" onClick=${() => nudgePills(1)}><${Icon} n="right" /></button>`}
      </div>` : html`<span class="grow"></span>`}
      <div class="cm-preview-bar-acts">
        ${!launcher && active?.kind === 'file' && html`
          <button type="button" class="icon-btn" aria-label=${t('agents.files.copy_path')} title=${active.path} onClick=${() => copyText(active.path).then(() => toast(t('agents.copied')))}><${Icon} n="copy" /></button>
          <button type="button" class="icon-btn" aria-label=${t('common.refresh')} title=${t('common.refresh')} onClick=${() => refresh(n => n + 1)}><${Icon} n="refresh" /></button>
          ${active.target && !renderer?.readsText && html`<a class="icon-btn" aria-label=${t('preview.external')} title=${t('preview.external')} href=${fileURL(active.path)} target="_blank" rel="noopener noreferrer"><${Icon} n="link" /></a>`}`}
        <button type="button" ref=${historyBtn} class="icon-btn cm-preview-hist" aria-label=${t('preview.history_n', { n: history.length })} title=${t('preview.history')}
          aria-expanded=${historyOpen} aria-haspopup="dialog" onClick=${() => setHistoryOpen(v => !v)}>
          <${Icon} n="history" />${history.length > 0 && html`<em class="cm-ptab-n">${history.length > 99 ? '99+' : history.length}</em>`}
        </button>
        ${historyOpen && html`<${Popover} sheet anchor=${historyBtn.current} label=${t('preview.history')} width=${320} onClose=${() => setHistoryOpen(false)}>
          <${HistoryList} entries=${history} open=${items.size}
            onReopen=${e => { setHistoryOpen(false); select(e.item); }}
            onCloseAll=${() => { setHistoryOpen(false); setPicked(null); setGrant(null); updatePrefs(p => closeAllPref(p, [...items.keys()])); }}
            onClear=${() => updatePrefs(p => clearHistoryPref(p))} />
        </${Popover}>`}
        <button type="button" class="icon-btn" aria-label=${t('preview.add_web')} title=${t('preview.add_web')} aria-pressed=${!!launcher} onClick=${() => setLauncher(l => l ? null : { target: portTarget })}>
          <${Icon} n="globe" />
        </button>
        <button type="button" ref=${expand} class="icon-btn" aria-label=${t(full ? 'preview.reduce' : 'preview.expand')} title=${t(full ? 'preview.reduce' : 'preview.expand')} aria-pressed=${full} onClick=${() => full ? reduce() : setFull(true)}>
          <${Icon} n=${full ? 'shrink' : 'expand'} />
        </button>
        <button type="button" class="icon-btn" aria-label=${t('agents.preview.close')} title=${t('agents.preview.close')} onClick=${close}>
          <${Icon} n="close" />
        </button>
      </div>
    </div>
    <div class="cm-preview-body">
    ${launcher ? html`<${WebLauncher} key=${identity(launcher)} suggestion=${launcher} onOpen=${select} cancel=${() => setLauncher(null)} />`
    : !active ? html`<div class="up-empty">
        <p class="muted">${t('preview.empty')}</p>
        ${livePorts.length > 0 && html`<div class="up-empty-ports">
          <small class="muted">${t('preview.ports')}</small>
          <div class="up-toolbar">${livePorts.map(port => html`<button type="button" class="btn sm" key=${port}
            disabled=${openingPort === port}
            onClick=${() => select({ kind: 'port', target: portTarget, port, path: '/' })}>
            <${Icon} n="globe" /><span>:${port}</span></button>`)}</div>
        </div>`}
      </div>`
    : waitingTarget ? html`<p class="up-status" role="status">${t('connections.mcp.loading')}</p>`
    : missingMachine ? html`<p class="up-status" role="status">${t('preview.unknown_machine')}</p>`
    : active.kind === 'port' && !grant ? html`<p class="up-status" role="status">${t('connections.mcp.loading')}</p>`
    : html`<${RenderItem} key=${identity(active) + revision + ':' + activeAt} renderer=${renderer} grant=${grant}
      item=${active} session=${session} select=${select} fileURL=${fileURL} />`}
    </div></dialog>`;
}
