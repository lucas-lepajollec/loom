import { html, useState, useEffect, useRef, useMemo, useStore, cls } from '../../core/lib.js';
import { t, locale } from '../../core/i18n.js';
import { get } from '../../core/api.js';
import { go } from '../../core/state.js';
import { Icon } from '../../ui/icons.js';
import { Seg } from '../../ui/controls.js';
import { copyText } from '../../ui/clipboard.js';
import { toast } from '../../ui/dialog.js';
import { CliMark } from './new-session.js';
import { nativeCliLabel, nativeSessions, refreshNative } from './native-store.js';
import { projectOf } from './store.js';
import { SpawnSubagentForm } from './inspector.js';
import { PreviewTab } from '../previews/tab.js';
import {
  panelState, DEFAULT_PANEL_WIDTH, clampPanelWidth, setLivePanelWidth, savePanelWidth,
  previewFor, openPreview, closePreview,
} from './panel-state.js';

function NativeFilesTab({ dir, target, onOpenFile }) {
  const [cwd, setCwd] = useState(dir || '');
  const [entries, setEntries] = useState([]);
  const [query, setQuery] = useState('');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => { setCwd(dir || ''); }, [dir]);
  useEffect(() => {
    if (!cwd) return;
    let active = true;
    setLoading(true); setError('');
    const rel = cwd.replace(/^\/+/, '') || '.';
    get('/api/files/list?scope=machine&machine=' + encodeURIComponent(target || 'local') + '&path=' + encodeURIComponent(rel))
      .then(r => { if (active) { setEntries(Array.isArray(r?.entries) ? r.entries : []); setLoading(false); } })
      .catch(e => { if (active) { setError(e.message); setEntries([]); setLoading(false); } });
    return () => { active = false; };
  }, [cwd, target]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return q ? entries.filter(e => String(e.name || '').toLowerCase().includes(q)) : entries;
  }, [entries, query]);

  const canUp = cwd && dir && cwd !== dir && cwd.startsWith(dir);
  const goUp = () => {
    const i = cwd.lastIndexOf('/');
    if (i > 0) setCwd(cwd.slice(0, i));
  };

  return html`<div class="cm-files-tab">
    <div class="cm-insp-bar">
      ${canUp && html`<button type="button" class="icon-btn" aria-label=${t('agents.new.up')} onClick=${goUp}><${Icon} n="left" /></button>`}
      <div class="search cm-files-search">
        <${Icon} n="search" />
        <input type="search" value=${query} placeholder=${t('agents.insp.files')} onInput=${e => setQuery(e.target.value)} />
        ${query && html`<button type="button" class="icon-btn" aria-label=${t('agents.cancel')} onClick=${() => setQuery('')}><${Icon} n="close" /></button>`}
      </div>
    </div>
    <div class="cm-files-root mono trunc" title=${cwd}>${cwd}</div>
    ${error && html`<p class="msg-err">${error}</p>`}
    ${loading && !entries.length && html`<div class="skeleton" style="height:28px"></div><div class="skeleton" style="height:28px"></div>`}
    ${!loading && !filtered.length && !error && html`<p class="muted">${t('agents.new.no_subfolders')}</p>`}
    ${filtered.length > 0 && html`<ul class="cm-tree">${filtered.map(e => {
      const full = cwd.replace(/\/$/, '') + '/' + e.name;
      const isDir = e.dir || e.type === 'directory';
      return html`<li key=${e.name}><button type="button" onClick=${() => isDir ? setCwd(full) : onOpenFile(full)}>
        <${Icon} n=${isDir ? 'folder' : 'file'} /><span class="trunc">${e.name}</span>
      </button></li>`;
    })}</ul>`}
  </div>`;
}

export function NativeInspector({
  id, routeId, target, session, status, live, busy,
  model, models, settings, usage, terminal,
  open, onClose, narrowView,
  onToggleTerminal, onAct, onRename, onTogglePin, onCloseSession,
}) {
  const [tab, setTab] = useState('info');
  const [childProfiles, setChildProfiles] = useState(null);
  const [showSpawn, setShowSpawn] = useState(false);
  const width = useStore(panelState, p => p.width);
  const preview = useStore(panelState, p => previewFor(p, routeId));
  const allNative = useStore(nativeSessions, s => s.rows);
  const children = useMemo(() => allNative.filter(r => r.parentId === id || r.parent_id === id), [allNative, id]);
  const hasPreview = !!(preview.active || preview.detected.length > 0);
  const dragRef = useRef(null);

  useEffect(() => {
    if (preview.active) setTab('preview');
  }, [preview.active]);

  const openFilePreview = path => {
    openPreview(routeId, path);
    setTab('preview');
  };

  const openSpawn = async () => {
    setShowSpawn(true);
    if (childProfiles) return;
    try {
      const data = await get('/api/agents/native');
      const list = Array.isArray(data?.profiles) ? data.profiles : [];
      setChildProfiles(list.filter(p => p.available && p.conversation).map(p => ({ id: p.id, label: nativeCliLabel(p.id) })));
    } catch (e) { toast(e.message, 'err'); }
  };

  const onResizeDown = e => {
    e.preventDefault();
    const startX = e.clientX;
    const startW = width || DEFAULT_PANEL_WIDTH;
    document.body.classList.add('cm-dragging');
    const move = ev => setLivePanelWidth(clampPanelWidth(startW + (startX - ev.clientX)));
    const up = ev => {
      document.body.classList.remove('cm-dragging');
      savePanelWidth(clampPanelWidth(startW + (startX - ev.clientX)));
      removeEventListener('pointermove', move);
      removeEventListener('pointerup', up);
    };
    addEventListener('pointermove', move);
    addEventListener('pointerup', up);
  };

  const provider = session?.provider || 'claude';
  const cliName = nativeCliLabel(provider);
  const working = status === 'working' || status === 'starting';
  const effortSetting = settings?.effort;
  const permSetting = settings?.permissions;
  const createdStr = session?.created ? new Date(session.created).toLocaleString(locale(), { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '—';

  const tabs = [
    { id: 'info', label: t('agents.insp.info') },
    { id: 'files', label: t('agents.insp.files') },
    ...(target === 'local' ? [{ id: 'subagents', label: t('agents.insp.subagents'), count: children.length }] : []),
    ...(hasPreview ? [{ id: 'preview', label: t('agents.insp.preview') }] : []),
  ];

  const inner = html`<aside class=${cls('cm-insp', open && 'open')} style=${!narrowView ? `--insp-w:${width}px` : undefined}>
    ${!narrowView && html`<div class="cm-insp-resize" ref=${dragRef} onPointerDown=${onResizeDown} onDblClick=${() => savePanelWidth(DEFAULT_PANEL_WIDTH)} aria-hidden="true"><i></i></div>`}
    <header class="cm-panel-h">
      <b>${t('agents.insp.title')}</b>
      <span class="grow"></span>
      <button type="button" class="icon-btn" aria-label=${t('agents.cancel')} onClick=${onClose}><${Icon} n="close" /></button>
    </header>
    <div class="cm-panel-tabs-wrap">
      <div class="cm-panel-tabs" role="tablist">
        ${tabs.map(tb => html`<button type="button" key=${tb.id} role="tab" aria-selected=${String(tab === tb.id)}
          class=${cls('cm-ptab', tab === tb.id && 'on')} onClick=${() => setTab(tb.id)}>
          <span>${tb.label}</span>
          ${tb.count > 0 && html`<em class="cm-ptab-n">${tb.count}</em>`}
        </button>`)}
      </div>
    </div>
    <div class=${cls('cm-panel-body', tab === 'preview' && 'is-preview')}>
      ${tab === 'info' && html`<div class="cm-tab-pane">
        <div class="cm-hero-card">
          <div class="cm-hero-top">
            <${CliMark} mode=${provider} size="md" />
            <div class="cm-hero-id">
              <b class="trunc">${session?.name || cliName}</b>
              <span class=${cls('cm-hero-state', 'st-' + status)}>
                ${working && html`<span class="loom-pulse" aria-hidden="true"><i></i><i></i><i></i><i></i></span>`}
                <span>${t(`native.${status}`)}</span>
              </span>
            </div>
          </div>
          ${session?.dir && html`<button type="button" class="cm-hero-dir" title=${session.dir} onClick=${() => { copyText(session.dir); toast(t('agents.copied')); }}>
            <${Icon} n="folder" /><span class="mono trunc">${session.dir}</span><${Icon} n="copy" class="cm-hero-copy" />
          </button>`}
        </div>

        <${Seg} label=${t('agents.view.label')} value=${terminal ? 'term' : 'chat'} onChange=${v => {
          if ((v === 'term') !== !!terminal) onToggleTerminal();
        }} options=${[
          { value: 'chat', label: t('agents.view.chat') },
          { value: 'term', label: t('agents.view.terminal') },
        ]} />

        <div class="cm-panel-rows">
          <div class="cm-kv"><span>${t('native.cli')}</span><b class="cm-panel-cli"><${CliMark} mode=${provider} size="xs" />${cliName}</b></div>
          <div class="cm-kv"><span>${t('native.machine')}</span><b>${target === 'local' ? t('native.local') : target}</b></div>
          <div class="cm-kv"><span>${t('native.model')}</span>
            ${models.length > 0 && live
              ? html`<select class="input sm native-kv-select" aria-label=${`${t('agents.insp.info')} · ${t('native.model')}`} value=${model} disabled=${busy || status !== 'ready'} onChange=${e => onAct('model', e.target.value)}>
                  ${!model && html`<option value="">—</option>`}
                  ${models.map(o => html`<option value=${o.id}>${o.label}</option>`)}
                </select>`
              : html`<b>${model || '—'}</b>`}
          </div>
          ${effortSetting && html`<div class="cm-kv"><span>${t('native.effort')}</span>
            <select class="input sm native-kv-select" aria-label=${`${t('agents.insp.info')} · ${t('native.effort')}`} value=${effortSetting.text} disabled=${busy || !live || status !== 'ready'} onChange=${e => onAct('effort', e.target.value)}>
              ${effortSetting.options.map(o => html`<option value=${o.id}>${o.label}</option>`)}
            </select>
          </div>`}
          ${permSetting && html`<div class="cm-kv"><span>${t('native.permissions')}</span>
            <select class="input sm native-kv-select" aria-label=${`${t('agents.insp.info')} · ${t('native.permissions')}`} value=${permSetting.text} disabled=${busy || !live || status !== 'ready'} onChange=${e => onAct('permissions', e.target.value)}>
              ${permSetting.options.map(o => html`<option value=${o.id}>${o.label}</option>`)}
            </select>
          </div>`}
          <div class="cm-kv"><span>${t('agents.info.created')}</span><b>${createdStr}</b></div>
          ${usage && html`<div class="cm-kv"><span>${t('native.usage')}</span><b class="mono" title=${usage}>${usage}</b></div>`}
        </div>

        <div class="cm-panel-acts">
          <button type="button" class="btn sm" onClick=${onRename}><${Icon} n="edit" /><span>${t('agents.session.rename')}</span></button>
          <button type="button" class="btn sm" onClick=${onTogglePin}><${Icon} n="star" /><span>${t(session?.pinned ? 'app.shell.desepingler' : 'app.shell.epingler')}</span></button>
          ${live
            ? html`<button type="button" class="btn sm" disabled=${busy} onClick=${onCloseSession}><${Icon} n="close" /><span>${t('native.close')}</span></button>`
            : html`<button type="button" class="btn sm primary" disabled=${busy} onClick=${() => onAct('resume')}><${Icon} n="play" /><span>${t('native.resume')}</span></button>`}
        </div>
      </div>`}

      ${tab === 'files' && html`<div class="cm-tab-pane">
        <${NativeFilesTab} dir=${session?.dir} target=${target} onOpenFile=${openFilePreview} />
      </div>`}

      ${tab === 'subagents' && html`<div class="cm-tab-pane">
        <div class="cm-subs-wrap">
          ${live && !showSpawn && html`<button type="button" class="btn sm" onClick=${openSpawn}><${Icon} n="plus" /><span>${t('agents.orch.new_subagent')}</span></button>`}
          ${showSpawn && childProfiles && html`<${SpawnSubagentForm} session=${{ id, mode: provider }} nativeProfiles=${childProfiles}
            onCancel=${() => setShowSpawn(false)} onSpawned=${() => { setShowSpawn(false); refreshNative().catch(() => {}); }} />`}
          ${children.length > 0 ? html`<ul class="cm-subs">${children.map(c => html`<li key=${c.id}>
            <button type="button" onClick=${() => go('agents', 'native', c.id)}>
              <${CliMark} mode=${c.provider} size="sm" />
              <span class="grow"><b class="trunc">${c.name || nativeCliLabel(c.provider)}</b><small class="trunc muted">${c.dir ? projectOf(c.dir) : ''}</small></span>
              <${Icon} n="chevron" class="cm-sub-chev" />
            </button>
          </li>`)}</ul>` : !showSpawn && html`<p class="muted">${t('agents.rail.empty')}</p>`}
        </div>
      </div>`}

      ${tab === 'preview' && html`<div class="cm-tab-pane">
        <${PreviewTab} sessionId=${routeId} workingDir=${session?.dir || ''} target=${target}
          active=${preview.active} detected=${preview.detected}
          onSelect=${p => openPreview(routeId, p)} onClose=${p => closePreview(routeId, p)} />
      </div>`}
    </div>
  </aside>`;

  if (narrowView) return inner;
  return html`<div class=${cls('cm-insp-shell', open && 'open')} style=${open ? `width:${width}px` : 'width:0'}>${inner}</div>`;
}
