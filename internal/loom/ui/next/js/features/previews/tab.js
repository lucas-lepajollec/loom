import { html, useState, useRef, useEffect, useLayoutEffect } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { get, post, request } from '../../core/api.js';
import { Icon } from '../../ui/icons.js';
import { copyText } from '../../ui/clipboard.js';
import { toast } from '../../ui/dialog.js';
import { api } from '../agents/client.js';
import { useOrchestrationLive } from '../agents/orchestration.js';
import { matchRenderer } from './renderers.js';
import { appPath, previewFileURL, useAgentFiles } from './navigation.js';
import { arrange, mergeMentions, previewKey, loadUserPrefs, saveUserPrefs, touchPref, closePref, clearHistoryPref, toggleFavorite, favoriteEntries } from './deck.js';

const identity = previewKey;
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

function PreviewMenu({ favorites, recent, history, active, onSelect, onLaunch, onDismiss, onClear }) {
  const [query, setQuery] = useState('');
  const input = useRef();
  useEffect(() => { if (matchMedia('(pointer:fine)').matches) input.current?.focus(); }, []);
  const needle = query.trim().toLowerCase();
  const filter = entries => needle ? entries.filter(e => (title(e.item) + ' ' + e.item.path).toLowerCase().includes(needle)) : entries;
  const groups = [[t('preview.favorites'), filter(favorites)], [t('preview.recent'), filter(recent)], [t('preview.history'), filter(history)]];
  const group = ([name, shown]) => {
    if (!shown.length) return null;
    return html`<section key=${name} class="up-menu-section"><h3>${name}</h3>
      ${shown.map(({ key, item }) => {
        const label = title(item);
        const detail = item.kind === 'port' ? (item.target || 'local') + ' · ' + item.path
          : item.kind === 'document' || item.path === label ? '' : item.path;
        return html`<button key=${key} type="button" class="up-menu-row" aria-current=${key === active ? 'true' : undefined}
          onClick=${() => onSelect(item)}>
          <${Icon} n=${matchRenderer(item)?.icon || 'file'} />
          <span><b class="trunc">${label}</b>${detail && html`<small class="trunc">${detail}</small>`}</span>
          ${key === active && html`<${Icon} n="check" />`}
        </button>`;
      })}
    </section>`;
  };
  return html`<div class="up-menu" role="dialog" aria-label=${t('preview.choose')}>
    <label class="up-menu-search"><${Icon} n="search" /><input ref=${input} type="search" aria-label=${t('preview.history_search')}
      placeholder=${t('preview.history_search')} value=${query} onInput=${e => setQuery(e.currentTarget.value)} /></label>
    <div class="up-menu-items">
      ${groups.map(group)}
      ${groups.every(([, entries]) => !entries.length) && html`<p class="up-menu-empty">${t(needle ? 'preview.history_none_match' : 'preview.empty')}</p>`}
    </div>
    <div class="up-menu-foot">
      <button type="button" class="up-menu-row" onClick=${onLaunch}><${Icon} n="globe" /><span>${t('preview.add_web')}</span></button>
      ${active && html`<button type="button" class="up-menu-row" onClick=${onDismiss}><${Icon} n="close" /><span>${t('preview.remove_current')}</span></button>`}
      ${history.length > 0 && html`<button type="button" class="up-menu-row" onClick=${onClear}><${Icon} n="history" /><span>${t('preview.history_clear')}</span></button>`}
    </div>
  </div>`;
}

export function PreviewTab({ session, preview, onClose, panelClose = false }) {
  const pushed = useSuggestions(session.id);
  const [picked, setPicked] = useState(null), [grant, setGrant] = useState(null);
  const [launcher, setLauncher] = useState(null), [full, setFull] = useState(false), [revision, refresh] = useState(0);
  const [target, setTarget] = useState(session.agent ? '' : (session.target || 'local'));
  const [livePorts, setLivePorts] = useState([]), [openingPort, setOpeningPort] = useState(0);
  const [menu, setMenu] = useState(false), [missing, setMissing] = useState({});
  const [fileCheck, setFileCheck] = useState(null);
  const dialog = useRef(), expand = useRef(), menuBox = useRef(), menuButton = useRef();
  const runningApps = useRef(new Map()), selection = useRef(0);
  const [prefs, setPrefs] = useState(() => loadUserPrefs(session.id));
  const updatePrefs = fn => setPrefs(p => {
    const next = fn(p); saveUserPrefs(session.id, next); return next;
  });

  useEffect(() => {
    if (!session.agent) return;
    let active = true;
    get('/api/machines/roles').then(r => {
      if (active && typeof r.roles?.codeman === 'string') setTarget(r.roles.codeman);
    }).catch(() => {});
    return () => { active = false; };
  }, [session.agent]);
  const portTarget = target || 'local';

  useEffect(() => {
    let active = true;
    get('/api/previews/ports?target=' + encodeURIComponent(portTarget))
      .then(r => { if (active) setLivePorts(Array.isArray(r.ports) ? r.ports : []); })
      .catch(() => { if (active) setLivePorts([]); });
    return () => { active = false; };
  }, [portTarget, revision]);

  useLayoutEffect(() => {
    const el = dialog.current;
    if (!el) return;
    if (full) { el.close(); el.showModal(); }
    else if (!el.open) el.show();
    return () => el.close();
  }, [full]);

  useEffect(() => {
    if (!menu) return;
    const close = event => { if (!menuBox.current?.contains(event.target)) setMenu(false); };
    document.addEventListener('pointerdown', close);
    return () => document.removeEventListener('pointerdown', close);
  }, [menu]);

  function reduce() { setFull(false); requestAnimationFrame(() => expand.current?.focus()); }
  function closeMenu() { setMenu(false); menuButton.current?.focus({ preventScroll: true }); }

  const mentions = mergeMentions(preview.mentions || {}, [
    ...[...(preview.recent || []), ...(preview.detected || [])].map(p => ({ item: file(p), at: 1 })),
    ...pushed.map(p => ({ item: { ...p, explicitTarget: true }, at: p.at || 1 })),
  ]);
  const pickedKey = picked ? previewKey(picked) : '';
  const { open: recent, history } = arrange(mentions, prefs, pickedKey);
  const favorites = favoriteEntries(mentions, prefs);
  const favoriteKeys = new Set(favorites.map(e => e.key));
  const fallback = recent.find(({ key, item }) => ['file', 'document'].includes(item.kind)
    && (!missing[key] || missing[key] < (mentions[key]?.at || 0))
    && (item.kind !== 'document' || typeof item.content === 'string'))?.item;
  const active = picked?.kind === 'document' ? (mentions[pickedKey]?.item || picked) : picked || fallback;
  const activeKey = active ? previewKey(active) : '';
  const activeAt = active?.kind === 'file' ? (mentions[activeKey]?.at || 0) : 0;
  const renderer = active && matchRenderer(active);
  const fileURL = path => previewFileURL(active, session, path);

  async function select(raw, opened) {
    const seq = ++selection.current;
    setFileCheck(null);
    let result = raw;
    if (raw.kind === 'file' && raw.path.startsWith('/') && useAgentFiles(raw, session)) {
      setOpeningPort(0);
      setFileCheck({ pending: true });
      try {
        const probe = await request(previewFileURL(raw, session), { method: 'HEAD', timeout: 15000 });
        if (seq !== selection.current) return;
        if (probe.status === 404) {
          const attachment = await api.registerPreviewAttachment(session.id, raw.path);
          if (seq !== selection.current) return;
          if (typeof attachment?.attachmentId !== 'string' || !attachment.attachmentId) throw new Error(t('preview.file_missing'));
          result = { ...raw, attachmentId: attachment.attachmentId };
        }
        setFileCheck(null);
      } catch (error) {
        if (seq !== selection.current) return;
        setFileCheck({ error: error.status === 404 ? t('preview.file_missing') : error.message });
      }
    }
    const item = raw.kind === 'port' ? { ...raw, target: raw.target || portTarget } : raw;
    if (item.kind === 'port') {
      const key = JSON.stringify([item.target, item.port]);
      if (!opened) {
        const info = runningApps.current.get(key);
        if (!info || info.expires * 1000 <= Date.now()) {
          setOpeningPort(item.port);
          const r = await post('/api/previews', { action: 'open', target: item.target, port: item.port,
            path: appPath(item.path || '/') || '/', consent: true });
          if (r.ok) runningApps.current.set(key, r.preview);
          if (seq !== selection.current) return;
          setOpeningPort(0);
          if (!r.ok) { setLauncher(item); toast(r.error, 'err'); return; }
          opened = r;
        } else {
          opened = { preview: info, url: info.origin + (appPath(item.path || '/') || '/') };
        }
      }
      runningApps.current.set(key, opened.preview);
      if (session.id) post('/api/previews/session', { ...item, session_id: session.id }).catch(() => {});
    }
    setOpeningPort(0);
    setLauncher(null); setGrant(opened || null); setPicked(result);
    updatePrefs(p => touchPref(p, raw));
  }

  // Explicit intent from a conversation link, a cited file or terminal.
  const requested = preview.request?.item || (preview.active && file(preview.active));
  const requestedKey = requested ? previewKey(requested) : '';
  const requestStamp = preview.request?.seq ?? (session.agent ? preview.recent : undefined);
  useEffect(() => {
    if (requested) select(requested);
  }, [requestedKey, requestStamp]);
  useEffect(() => () => { selection.current++; }, []);

  async function stopApp() {
    if (!grant || active?.kind !== 'port') return true;
    const result = await post('/api/previews', { action: 'close', id: grant.preview.id });
    if (!result.ok) { toast(result.error, 'err'); return false; }
    runningApps.current.delete(JSON.stringify([active.target || portTarget, active.port]));
    return true;
  }

  async function dismiss() {
    closeMenu();
    selection.current++;
    setFileCheck(null); setOpeningPort(0);
    if (!await stopApp()) return;
    updatePrefs(p => closePref(p, activeKey));
    setPicked(null); setGrant(null);
  }

  async function close() {
    selection.current++;
    if (!await stopApp()) return;
    setMenu(false); setGrant(null); setPicked(null); setFull(false); onClose();
  }

  return html`<dialog ref=${dialog} aria-label=${t('agents.insp.preview')} class=${'cm-preview up-tab' + (full ? ' up-full' : '')}
    onCancel=${e => { e.preventDefault(); if (menu) closeMenu(); else reduce(); }}
    onKeyDown=${e => { if (e.key !== 'Escape') return; if (menu || full) { e.preventDefault(); e.stopPropagation(); if (menu) closeMenu(); else reduce(); } }}>
    <div class="cm-preview-bar">
      <div class="up-picker" ref=${menuBox}>
        <button type="button" ref=${menuButton} class="up-picker-button" aria-haspopup="dialog" aria-expanded=${menu} onClick=${() => setMenu(v => !v)}>
          <${Icon} n=${!launcher && renderer ? renderer.icon : 'eye'} /><b class="trunc">${!launcher && active ? title(active) : t('preview.choose')}</b><${Icon} n="chevron" />
        </button>
        ${menu && html`<${PreviewMenu} active=${activeKey} favorites=${favorites}
          recent=${recent.filter(e => !favoriteKeys.has(e.key))} history=${history.filter(e => !favoriteKeys.has(e.key))}
          onSelect=${item => { closeMenu(); select(item); }}
          onLaunch=${() => { closeMenu(); selection.current++; setOpeningPort(0); setFileCheck(null); setLauncher({ target: portTarget }); }}
          onDismiss=${dismiss} onClear=${() => updatePrefs(clearHistoryPref)} />`}
      </div>
      <div class="cm-preview-bar-acts">
        ${!launcher && active && html`<button type="button" class="icon-btn up-favorite" aria-pressed=${favoriteKeys.has(activeKey)}
          aria-label=${t(favoriteKeys.has(activeKey) ? 'preview.unfavorite' : 'preview.favorite')}
          title=${t(favoriteKeys.has(activeKey) ? 'preview.unfavorite' : 'preview.favorite')} onClick=${() => updatePrefs(p => toggleFavorite(p, active))}><${Icon} n="star" /></button>`}
        ${!launcher && active?.kind === 'file' && html`<button type="button" class="icon-btn up-copy-path" aria-label=${t('agents.files.copy_path')} title=${active.path}
          onClick=${() => copyText(active.path).then(() => toast(t('agents.copied')))}><${Icon} n="copy" /></button>`}
        ${!launcher && active && html`<button type="button" class="icon-btn" aria-label=${t('common.refresh')} title=${t('common.refresh')}
          onClick=${() => { setMissing({}); if (fileCheck?.error && active) select(active); refresh(n => n + 1); }}><${Icon} n="refresh" /></button>`}
        <button type="button" ref=${expand} class="icon-btn" aria-label=${t(full ? 'preview.reduce' : 'preview.expand')}
          title=${t(full ? 'preview.reduce' : 'preview.expand')} aria-pressed=${full} onClick=${() => full ? reduce() : setFull(true)}>
          <${Icon} n=${full ? 'shrink' : 'expand'} />
        </button>
        ${(!panelClose || full) && html`<button type="button" class="icon-btn" aria-label=${t('agents.preview.close')} title=${t('agents.preview.close')} onClick=${close}>
          <${Icon} n="close" />
        </button>`}
      </div>
    </div>
    <div class="cm-preview-body">
      ${launcher ? html`<${WebLauncher} key=${identity(launcher)} suggestion=${launcher} onOpen=${select} cancel=${() => setLauncher(null)} />`
        : fileCheck?.error ? html`<p class="up-status" role="alert">${fileCheck.error}</p>`
        : openingPort || fileCheck?.pending ? html`<p class="up-status" role="status">${t('connections.mcp.loading')}</p>`
        : !active ? html`<div class="up-empty"><p class="muted">${t('preview.empty')}</p>
          ${livePorts.length > 0 && html`<div class="up-empty-ports"><small class="muted">${t('preview.ports')}</small>
            <div class="up-toolbar">${livePorts.map(port => html`<button type="button" class="btn sm" key=${port}
              onClick=${() => select({ kind: 'port', target: portTarget, port, path: '/' })}><${Icon} n="globe" /><span>:${port}</span></button>`)}</div>
          </div>`}</div>`
        : renderer && html`<${RenderItem} key=${activeKey + ':' + revision + ':' + activeAt} renderer=${renderer} grant=${grant}
          item=${active} session=${session} select=${select} fileURL=${fileURL}
          onUnavailable=${() => { if (!picked) setMissing(m => ({ ...m, [activeKey]: Date.now() })); }} />`}
    </div></dialog>`;
}
