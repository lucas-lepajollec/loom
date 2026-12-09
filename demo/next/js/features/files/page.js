// Fichiers : le second cerveau, un dossier où travaillent les agents.
// Arborescence à gauche (comme Obsidian), la note au centre, éditée en rendu :
// le Markdown n'apparaît que sur demande. Enregistrement automatique ; si un
// agent a modifié la note entre-temps, Loom le signale au lieu d'écraser.
// Le second cerveau suit sa machine configurée. L’explorateur sélectionne
// une machine indépendamment et garde ses liens vers cette machine.
import { h as preactH } from 'preact';
import { t } from '../../core/i18n.js';
import { html, useState, useEffect, useRef, cls } from '../../core/lib.js';
import { Icon } from '../../ui/icons.js';
import { DropdownButton, Menu, Empty } from '../../ui/controls.js';
import { prompt, confirm, toast } from '../../ui/dialog.js';
import { get, post } from '../../core/api.js';
import { app, go } from '../../core/state.js';
import { NoteEditor, isNote } from './editor.js';
import { SidePortal } from '../../app/side-slot.js';
import { usePhone } from '../../core/viewport.js';
import { BurgerButton } from '../../app/phone-nav.js';
import { usePullRefresh } from '../../app/touch.js';
import { ago } from '../agents/rail.js';
import {
  FileLocation, fileQuery, machineFilesRoute, useFileLocation,
  filesCache, listCacheKey, loadSession, saveSession, loadMachineState, saveMachineState,
} from './location.js';
const load = (k, d) => { try { return JSON.parse(localStorage.getItem(k)) ?? d; } catch (_) { return d; } };
const save = (k, v) => { try { localStorage.setItem(k, JSON.stringify(v)); } catch (_) {} };
const parentOf = p => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '');
const baseOf = p => p.slice(p.lastIndexOf('/') + 1);
const isImage = p => /\.(png|jpe?g|gif|webp|avif)$/i.test(p);
const openPath = (location, p) => go('files', location.scope === 'machine' ? machineFilesRoute(location.machine) : 'n', p);

async function op(location, body) {
  const r = await post('/api/files/op' + fileQuery(location), body);
  if (r.ok === false) toast(r.error || t('files.failed'), 'err');
  return r.ok !== false;
}

function TreeRow({ n, depth, current, open, toggle, refresh, filter }) {
  const location = useFileLocation();
  const [menu, setMenu] = useState(null);
  const isOpen = filter || open.has(n.path);
  const items = [
    ...(n.dir ? [{ label: t('files.new_note'), icon: 'plus', run: () => newNote(location, n.path, refresh) }, { label: t('files.new_folder'), icon: 'folder', run: () => newFolder(location, n.path, refresh) }, '-'] : []),
    { label: t('files.rename'), icon: 'edit', run: () => renameEntry(location, n, refresh, current) },
    { label: t('files.delete'), icon: 'trash', danger: true, run: () => deleteEntry(location, n, refresh, current) },
  ];
  const activate = () => (n.dir ? toggle(n.path) : openPath(location, n.path));
  return html`<div class="fl-node">
    <div class=${cls('fl-row', current === n.path && 'on', n.dir && 'dir')} role="treeitem" aria-expanded=${n.dir ? String(isOpen) : undefined} aria-selected=${current === n.path ? 'true' : undefined}
        tabindex="0" style=${`padding-left:${8 + depth * 14}px`} onClick=${activate} onKeyDown=${e => e.key === 'Enter' && activate()}>
      ${n.dir ? html`<${Icon} n=${isOpen ? 'chevron' : 'right'} class="fl-caret" />` : html`<i class="fl-caret"></i>`}
      <span class="fl-name">${n.dir || !/\.md$/i.test(n.name) ? n.name : n.name.replace(/\.md$/i, '')}</span>
      ${n.outside && !(n.dir && isOpen) && html`<i class="fl-dot" title=${t('files.changed_outside')}></i>`}
      <button class="icon-btn fl-more" aria-label=${t('files.actions')} onClick=${e => { e.stopPropagation(); setMenu(e.currentTarget); }}><${Icon} n="more" /></button>
    </div>
    ${menu && html`<${Menu} anchor=${menu} onClose=${() => setMenu(null)} items=${items} />`}
    ${n.dir && isOpen && (n.children || []).map(c => html`<${TreeRow} key=${c.path} n=${c} depth=${depth + 1} current=${current} open=${open} toggle=${toggle} refresh=${refresh} filter=${filter} />`)}
  </div>`;
}

async function newNote(location, dir, refresh) {
  const name = await prompt(t('files.new_note'), { placeholder: t('files.note_name'), ok: t('files.create') });
  if (!name) return;
  const file = (dir ? dir + '/' : '') + (/\.[a-z0-9]+$/i.test(name) ? name : name + '.md');
  const r = await post('/api/files/write' + fileQuery(location), { path: file, content: '', create: true });
  if (r.ok === false) return toast(r.error || t('files.failed'), 'err');
  await refresh(); openPath(location, r.path);
}
async function newFolder(location, dir, refresh) {
  const name = await prompt(t('files.new_folder'), { placeholder: t('files.folder_name'), ok: t('files.create') });
  if (!name) return;
  if (await op(location, { op: 'mkdir', path: (dir ? dir + '/' : '') + name })) refresh();
}
async function renameEntry(location, n, refresh, current) {
  const name = await prompt(t('files.rename'), { value: n.name });
  if (!name || name === n.name) return;
  const to = (parentOf(n.path) ? parentOf(n.path) + '/' : '') + name;
  if (!await op(location, { op: 'rename', path: n.path, to })) return;
  await refresh();
  if (current === n.path) openPath(location, to);
  else if (current && current.startsWith(n.path + '/')) openPath(location, to + current.slice(n.path.length));
}
async function deleteEntry(location, n, refresh, current) {
  if (!await confirm(t('files.delete'), t('files.delete_text', { name: n.name }), { ok: t('files.delete'), danger: true })) return;
  if (!await op(location, { op: 'delete', path: n.path })) return;
  await refresh();
  if (current === n.path || (current && current.startsWith(n.path + '/'))) openPath(location);
}

const filterTree = (nodes, q) => nodes.flatMap(n => {
  if (n.dir) { const kids = filterTree(n.children || [], q); return kids.length ? [{ ...n, children: kids }] : []; }
  return n.name.toLowerCase().includes(q) ? [n] : [];
});

function Source({ sources, scopeNow, onBrain, onMachine, onRoot, refresh, actions }) {
  const { machine } = useFileLocation();
  const [menu, setMenu] = useState(null);
  const items = [
    { label: t('files.second_brain'), icon: scopeNow === 'brain' ? 'check' : 'star', run: onBrain },
    '-',
    ...sources.map(m => ({ label: m.name, icon: scopeNow === 'machine' && machine === m.id ? 'check' : 'server',
      disabled: !m.available, note: m.available ? '' : t('settings.machines.files_root_unavailable'), run: () => onMachine(m.id) })),
    '-',
    ...(scopeNow === 'brain' ? [{ label: t('files.change_root'), icon: 'folder', run: onRoot }] : []),
    { label: t('common.refresh'), icon: 'refresh', run: refresh },
  ];
  const name = sources.find(m => m.id === machine)?.name || machine;
  return html`<div class="fl-source">
    <div class="fl-tree-h">
      <${DropdownButton} class="sm fit" open=${menu} title=${name} onClick=${e => setMenu(e.currentTarget)}>
        <${Icon} n=${scopeNow === 'brain' ? 'star' : 'server'} /><span class="trunc">${scopeNow === 'brain' ? t('files.second_brain') : name}</span>
      </${DropdownButton}>
      ${menu && html`<${Menu} anchor=${menu} onClose=${() => setMenu(null)} items=${items} />`}
      <span class="grow"></span>${actions}
    </div>
    ${scopeNow === 'brain' && name && html`<p class="fl-root-path" title=${name}>${name}</p>`}
  </div>`;
}

// Toute la machine : chaque dossier se charge quand on l'ouvre, et son état
// (dossier ouvert + sous-dossiers dépliés) survit aux changements de page.
function LazyRow({ n, depth, current, expanded, toggleExpand, stamp, refreshAll, onSetBrain, onSetHome, onBrowse }) {
  const location = useFileLocation();
  const key = listCacheKey(location.machine, n.path);
  const open = n.dir && expanded.has(n.path);
  const [kids, setKids] = useState(() => (n.dir ? filesCache.lists.get(key)?.entries ?? null : null));
  const [menu, setMenu] = useState(null);
  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    get('/api/files/list?path=' + encodeURIComponent(n.path) + fileQuery(location, '&'), { signal: controller.signal })
      .then(r => {
        if (controller.signal.aborted) return;
        const entries = r.entries || [];
        filesCache.lists.set(key, { entries, root: r.root || '/' });
        setKids(entries);
      })
      .catch(e => {
        if (controller.signal.aborted) return;
        if (kids === null) setKids([]);
        toast(e.message, 'err');
      });
    return () => controller.abort();
  }, [open, n.path, location.machine, stamp]);
  useEffect(() => {
    if (n.dir && current && current.startsWith(n.path + '/') && !expanded.has(n.path)) toggleExpand(n.path, true);
  }, [current, n.path]);
  const activate = () => (n.dir ? toggleExpand(n.path) : openPath(location, n.path));
  const items = n.dir ? [
    { label: t('files.open_folder'), icon: 'folder', run: () => onBrowse(n.path) },
    { label: t('files.set_home'), icon: 'star', run: () => onSetHome(n.path) },
    { label: t('files.use_as_brain'), icon: 'star', run: () => onSetBrain(n.path) }, '-',
    { label: t('files.new_note'), icon: 'plus', run: () => newNote(location, n.path, refreshAll) }, { label: t('files.new_folder'), icon: 'folder', run: () => newFolder(location, n.path, refreshAll) }, '-',
    { label: t('files.rename'), icon: 'edit', run: () => renameEntry(location, n, refreshAll, current) }]
    : [{ label: t('files.rename'), icon: 'edit', run: () => renameEntry(location, n, refreshAll, current) }, { label: t('files.delete'), icon: 'trash', danger: true, run: () => deleteEntry(location, n, refreshAll, current) }];
  return html`<div class="fl-node">
    <div class=${cls('fl-row', current === n.path && 'on', n.dir && 'dir')} role="treeitem" aria-expanded=${n.dir ? String(open) : undefined} tabindex="0"
        style=${`padding-left:${8 + depth * 14}px`} onClick=${activate} onKeyDown=${e => e.key === 'Enter' && activate()}>
      ${n.dir ? html`<${Icon} n=${open ? 'chevron' : 'right'} class="fl-caret" />` : html`<i class="fl-caret"></i>`}
      <span class="fl-name">${n.name}</span>
      <button class="icon-btn fl-more" aria-label=${t('files.actions')} onClick=${e => { e.stopPropagation(); setMenu(e.currentTarget); }}><${Icon} n="more" /></button>
    </div>
    ${menu && html`<${Menu} anchor=${menu} onClose=${() => setMenu(null)} items=${items} />`}
    ${open && (kids === null ? html`<div class="fl-row" style=${`padding-left:${22 + depth * 14}px`}><span class="spinner"></span></div>`
      : kids.map(c => html`<${LazyRow} key=${c.path} n=${c} depth=${depth + 1} current=${current} expanded=${expanded} toggleExpand=${toggleExpand} stamp=${stamp} refreshAll=${refreshAll} onSetBrain=${onSetBrain} onSetHome=${onSetHome} onBrowse=${onBrowse} />`))}
  </div>`;
}

function MachineTree({ current, onSetBrain, header }) {
  const location = useFileLocation();
  const { machine } = location;
  const homeAPI = '/api/files/home?machine=' + encodeURIComponent(machine);
  const savedInit = useRef(null);
  if (!savedInit.current || savedInit.current.machine !== machine) {
    savedInit.current = { machine, state: loadMachineState(machine) };
  }
  const initialDir = savedInit.current.state.dir || null;
  const initialCache = initialDir ? filesCache.lists.get(listCacheKey(machine, initialDir)) : null;

  const [home, setHome] = useState('.');
  const [dir, setDir] = useState(initialDir);
  const [expanded, setExpanded] = useState(() => new Set(savedInit.current.state.open));
  const [top, setTop] = useState(() => initialCache?.entries ?? null);
  const [rootDir, setRootDir] = useState(() => initialCache?.root ?? '');
  const [error, setError] = useState('');
  const [stamp, setStamp] = useState(0);

  const toggleExpand = (path, forceOpen) => {
    setExpanded(prev => {
      const next = new Set(prev);
      const shouldOpen = forceOpen === undefined ? !next.has(path) : !!forceOpen;
      if (shouldOpen) next.add(path); else next.delete(path);
      saveMachineState(machine, { open: [...next] });
      return next;
    });
  };

  useEffect(() => {
    const controller = new AbortController();
    get(homeAPI, { signal: controller.signal }).catch(() => null).then(result => {
      if (controller.signal.aborted) return;
      const start = result?.path || '.';
      setHome(start);
      setDir(prev => {
        if (prev !== null) return prev;
        const chosen = current && start !== '.' && !current.startsWith(start + '/') ? '.' : start;
        saveMachineState(machine, { dir: chosen });
        return chosen;
      });
    });
    return () => controller.abort();
  }, [homeAPI]);

  useEffect(() => {
    if (dir === null) return;
    const key = listCacheKey(machine, dir);
    const cached = filesCache.lists.get(key);
    if (cached) { setTop(cached.entries); setRootDir(cached.root); }
    const controller = new AbortController();
    setError('');
    get('/api/files/list?path=' + encodeURIComponent(dir) + fileQuery(location, '&'), { signal: controller.signal })
      .then(result => {
        if (controller.signal.aborted) return;
        const entries = result.entries || [];
        const root = result.root || '/';
        filesCache.lists.set(key, { entries, root });
        setTop(entries);
        setRootDir(root);
      })
      .catch(e => {
        if (controller.signal.aborted) return;
        // Si le dossier mémorisé n'existe plus, revenir proprement au dossier d'accueil.
        if (dir !== '.' && dir !== home) {
          const fallback = home || '.';
          saveMachineState(machine, { dir: fallback });
          setDir(fallback);
          return;
        }
        setTop([]);
        setError(e.message);
      });
    return () => controller.abort();
  }, [dir, stamp, machine]);

  const browse = path => {
    const next = path || '.';
    const cached = filesCache.lists.get(listCacheKey(machine, next));
    setTop(cached ? cached.entries : null);
    setDir(next);
    saveMachineState(machine, { dir: next });
    setStamp(n => n + 1);
  };
  const setMachineHome = async path => {
    const r = await post(homeAPI, { path });
    if (!r.ok) return toast(r.error || t('files.failed'), 'err');
    setHome(r.path);
    browse(r.path);
    toast(t('files.home_saved'));
  };
  const refreshAll = async () => setStamp(x => x + 1);
  const pull = usePullRefresh(refreshAll);
  return html`<nav class="fl-tree" aria-label=${t('files.whole_machine')}>
    ${header(null, refreshAll)}
    <div class="fl-directory">
      <button type="button" class="icon-btn" disabled=${!dir || dir === '.'} title=${t('files.parent_folder')} aria-label=${t('files.parent_folder')} onClick=${() => browse(parentOf(dir))}><${Icon} n="left" /></button>
      <button type="button" class="btn sm" onClick=${() => browse('.') }>${t('files.filesystem_root')}</button>
      ${dir !== null && dir !== home && !error && top !== null && html`<button type="button" class="icon-btn" title=${t('files.set_home')} aria-label=${t('files.set_home')} onClick=${() => setMachineHome(dir)}><${Icon} n="star" /></button>`}
      ${home !== '.' && html`<button type="button" class="btn sm" onClick=${() => browse(home)}>${t('files.home_folder')}</button>`}
    </div>
    <div class="fl-list" role="tree" key=${dir || '.'} ...${pull}>
      ${error ? html`<p class="fl-empty" role="status">${error}</p>`
        : top === null ? html`<span class="spinner"></span>`
        : top.length ? top.map(n => html`<${LazyRow} key=${n.path} n=${n} depth=${0} current=${current} expanded=${expanded} toggleExpand=${toggleExpand} stamp=${stamp} refreshAll=${refreshAll}
          onSetBrain=${p => onSetBrain(rootDir, p)} onSetHome=${setMachineHome} onBrowse=${browse} />`) : html`<p class="fl-empty">${t('files.empty_folder')}</p>`}
    </div>
    <p class="fl-root-path mono">${dir && dir !== '.' ? rootDir.replace(/[\\/]+$/, '') + '/' + dir : rootDir}</p>
  </nav>`;
}

const recentlyModified = (nodes, since) => nodes.flatMap(n => n.dir ? recentlyModified(n.children || [], since) : n.modified > since ? [n] : []);

function Tree({ data, current, refresh, header, phone }) {
  const location = useFileLocation();
  const [open, setOpen] = useState(() => new Set(load('loom.files.open', [])));
  const [q, setQ] = useState(() => filesCache.searchQ || '');
  const onQuery = v => { filesCache.searchQ = v; setQ(v); };
  // La note ouverte reste visible : ses dossiers parents s'ouvrent.
  useEffect(() => {
    if (!current) return;
    const n = new Set(open); let p = parentOf(current), changed = false;
    while (p) { if (!n.has(p)) { n.add(p); changed = true; } p = parentOf(p); }
    if (changed) { setOpen(n); save('loom.files.open', [...n]); }
  }, [current]);
  const toggle = p => { const n = new Set(open); n.has(p) ? n.delete(p) : n.add(p); setOpen(n); save('loom.files.open', [...n]); };
  const query = q.trim().toLowerCase();
  const nodes = query ? filterTree(data.tree || [], query) : data.tree || [];
  const recent = phone && !query ? recentlyModified(nodes, Date.now() - 86400000).sort((a, b) => b.modified - a.modified).slice(0, 4) : [];
  const pull = usePullRefresh(refresh);
  return html`<nav class="fl-tree" aria-label=${t('files.tree')}>
    ${header(!phone && html`
      <button class="icon-btn" aria-label=${t('files.new_note')} title=${t('files.new_note')} onClick=${() => newNote(location, current ? parentOf(current) : '', refresh)}><${Icon} n="edit" /></button>
      <button class="icon-btn" aria-label=${t('files.new_folder')} title=${t('files.new_folder')} onClick=${() => newFolder(location, current ? parentOf(current) : '', refresh)}><${Icon} n="folder" /></button>`)}
    <label class="search fl-search"><${Icon} n="search" /><input placeholder=${t('files.search')} value=${q} onInput=${e => onQuery(e.target.value)} aria-label=${t('files.search')} /></label>
    <div class="fl-list" role="tree" ...${pull}>
      ${recent.length > 0 && html`<section class="fl-recent">
        <h2>${t('mobile.files_recent')}</h2>
        ${recent.map(n => html`<a class="phone-link" key=${n.path} href=${'#/files/n/' + encodeURIComponent(n.path)}>
          <${Icon} n="file" /><span><b class="trunc">${n.name.replace(/\.md$/i, '')}</b><small>${[parentOf(n.path), ago(n.modified)].filter(Boolean).join(' · ')}</small></span><${Icon} n="right" />
        </a>`)}
        <h2>${t('files.tree')}</h2>
      </section>`}
      ${nodes.map(n => html`<${TreeRow} key=${n.path} n=${n} depth=${0} current=${current} open=${open} toggle=${toggle} refresh=${refresh} filter=${!!query} />`)}
      ${!nodes.length && html`<p class="fl-empty">${query ? t('files.no_match') : t('files.empty_folder')}</p>`}
    </div>
    <p class="fl-root-path mono" title=${data.root}>${data.root}</p>
  </nav>`;
}

// Choisir ou créer le dossier du second cerveau.
function RootSetup({ data, machine, sources, apply, onCancel }) {
  const [target, setTarget] = useState(machine || 'local');
  const [path, setPath] = useState(data?.root || '');
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (target === machine && data?.root) { setPath(data.root); return; }
    const controller = new AbortController();
    get('/api/files/root' + fileQuery({ machine: target }), { signal: controller.signal })
      .then(result => { if (!controller.signal.aborted) setPath(value => value || result.root || ''); })
      .catch(() => {});
    return () => controller.abort();
  }, [target, machine, data?.root]);
  const choose = async create => {
    setBusy(true);
    try { await apply(target, path, create); } finally { setBusy(false); }
  };
  return html`<div class="fl-setup"><${Empty} icon="folder" title=${t('files.setup_title')} text=${t('files.setup_text')}>
    <label class="fl-setup-in"><span class="sr">${t('settings.machines.machines')}</span>
      <select class="input" value=${target} disabled=${busy} onChange=${e => { setPath(''); setTarget(e.currentTarget.value); }}>
        ${sources.map(m => html`<option value=${m.id} disabled=${!m.available} key=${m.id}>${m.name}</option>`)}
        ${!sources.some(m => m.id === target) && html`<option value=${target}>${target}</option>`}
      </select>
    </label>
    <label class="fl-setup-in"><span class="sr">${t('files.root')}</span><input class="input mono" value=${path} onInput=${e => setPath(e.target.value)} /></label>
    <div class="fl-setup-acts">${onCancel && html`<button class="btn" disabled=${busy} onClick=${onCancel}>${t('ui.dialog.annuler')}</button>`}<button class="btn" disabled=${busy || !path.trim()} onClick=${() => choose(false)}>${t('files.use_folder')}</button><button class="btn primary" disabled=${busy || !path.trim()} onClick=${() => choose(true)}>${t('files.create_folder')}</button></div>
  </${Empty}></div>`;
}

const allFiles = nodes => (nodes || []).flatMap(n => n.dir ? allFiles(n.children || []) : [n]);
const hasFile = (nodes, target) => (nodes || []).some(n => n.dir ? hasFile(n.children || [], target) : n.path === target);

function FilesHome({ data, refresh }) {
  const location = useFileLocation();
  const recent = allFiles(data?.tree)
    .sort((a, b) => (b.modified || 0) - (a.modified || 0))
    .slice(0, 6);
  return html`<section class="fl-view fl-home-wrap" aria-label=${t('files.second_brain')}>
    <div class="fl-home anim-rise">
      <div class="fl-home-head">
        <h1>${t('files.second_brain')}</h1>
        ${data?.root && html`<p class="mono fl-home-root" title=${data.root}>${data.root}</p>`}
        <div class="fl-home-acts">
          <button type="button" class="btn primary sm" onClick=${() => newNote(location, '', refresh)}><${Icon} n="edit" /><span>${t('files.new_note')}</span></button>
          <button type="button" class="btn sm fl-ghost-btn" onClick=${() => newFolder(location, '', refresh)}><${Icon} n="folder" /><span>${t('files.new_folder')}</span></button>
        </div>
      </div>
      ${recent.length > 0 ? html`<div class="fl-home-sec">
        <h2>${t('mobile.files_recent')}</h2>
        <div class="fl-home-grid">${recent.map(n => html`<button type="button" key=${n.path} class="fl-home-card" onClick=${() => openPath(location, n.path)}>
          <div class="fl-home-card-top">
            <${Icon} n="file" />
            <b class="trunc">${/\.md$/i.test(n.name) ? n.name.replace(/\.md$/i, '') : n.name}</b>
            ${n.outside && html`<i class="fl-dot" title=${t('files.changed_outside')}></i>`}
          </div>
          <small class="trunc">${[parentOf(n.path) || '/', n.modified ? ago(n.modified) : ''].filter(Boolean).join(' · ')}</small>
        </button>`)}</div>
      </div>` : html`<div class="fl-home-empty">
        <p>${t('files.pick_text')}</p>
      </div>`}
    </div>
  </section>`;
}

function Viewer({ path, refresh, narrow }) {
  const location = useFileLocation();
  const [file, setFile] = useState(null);
  const [raw, setRaw] = useState(false);
  const [state, setState] = useState('saved');
  const [menu, setMenu] = useState(null);
  const reload = async () => {
    try {
      const r = await get('/api/files/read?path=' + encodeURIComponent(path) + fileQuery(location, '&'));
      setFile(r.ok === false ? { error: r.error || t('files.failed') } : r);
    } catch (e) { setFile({ error: e.message || t('files.failed') }); }
    setState('saved');
  };
  useEffect(() => { setFile(null); setRaw(false); reload(); }, [path]);
  const crumbs = path.split('/');
  const items = [
    ...(file && typeof file.content === 'string' && isNote(path) ? [{ label: raw ? t('files.view_rendered') : t('files.view_markdown'), icon: 'file', run: () => setRaw(!raw) }] : []),
    { label: t('files.rename'), icon: 'edit', run: () => renameEntry(location, { path, name: baseOf(path) }, refresh, path) },
    '-',
    { label: t('files.delete'), icon: 'trash', danger: true, run: () => deleteEntry(location, { path, name: baseOf(path) }, refresh, path) },
  ];
  const closeFile = () => {
    if (location.scope === 'brain') {
      save('loom.files.last.brain', '');
      saveSession({ scope: 'brain', machine: '', path: '' });
    } else {
      saveMachineState(location.machine, { file: '' });
      saveSession({ scope: 'machine', machine: location.machine, path: '' });
    }
    openPath(location);
  };
  return html`<section class="fl-view" aria-label=${path}>
    <header class="fl-head">
      ${narrow ? html`<button type="button" class="icon-btn phone-back" aria-label=${t('files.back')} onClick=${closeFile}><${Icon} n="left" /></button>` : html`<button type="button" class="icon-btn fl-home-btn" aria-label=${t('files.back')} title=${t('files.back')} onClick=${closeFile}><${Icon} n="folder" /></button>`}
      <span class="fl-crumbs">${crumbs.map((c, i) => html`${i > 0 && html`<i>/</i>`}<span class=${i === crumbs.length - 1 ? 'here' : ''}>${i === crumbs.length - 1 ? c.replace(/\.md$/i, '') : c}</span>`)}</span>
      <span class="grow"></span>
      <span class=${cls('fl-state', state)}>${state === 'saving' ? t('files.saving') : state === 'dirty' ? t('files.unsaved') : state === 'conflict' ? t('files.conflict_short') : file && file.modified ? t('files.saved') : ''}</span>
      <button class="icon-btn fl-head-more" aria-label=${t('files.actions')} onClick=${e => setMenu(e.currentTarget)}><${Icon} n="more" /></button>
      ${menu && html`<${Menu} anchor=${menu} onClose=${() => setMenu(null)} items=${items} />`}
    </header>
    ${!file ? html`<div class="fl-body"><div class="skeleton" style="height:28px;width:50%"></div><div class="skeleton" style="height:16px;margin-top:18px"></div></div>`
      : file.error ? html`<${Empty} icon="alert" title=${t('files.failed')} text=${file.error} />`
      : isImage(path) ? html`<div class="fl-body fl-image"><img src=${'/api/files/raw?path=' + encodeURIComponent(path) + fileQuery(location, '&')} alt=${baseOf(path)} /></div>`
      : file.binary || file.too_large ? html`<${Empty} icon="file" title=${file.too_large ? t('files.too_large') : t('files.binary')} />`
      : html`<${NoteEditor} key=${path + (raw ? ':raw' : '')} path=${path} file=${file} raw=${raw || !isNote(path)} onState=${setState} onSaved=${m => { setFile(f => ({ ...f, modified: m })); refresh(); }} onReload=${reload} narrow=${narrow} />`}
  </section>`;
}

export function FilesPage({ route }) {
  const narrow = usePhone();
  const [data, setData] = useState(() => filesCache.brain);
  const [setup, setSetup] = useState(false);
  const [machines, setMachines] = useState(() => filesCache.machines || []);
  const [brainMachine, setBrainMachine] = useState(() => filesCache.brainMachine || '');
  const [failed, setFailed] = useState('');
  const sourceRead = useRef(0);
  const restored = useRef(false);

  const browsing = route.sub === 'm' || route.sub.startsWith('m:');
  const scopeNow = browsing ? 'machine' : 'brain';
  const browserMachine = route.sub.startsWith('m:') ? route.sub.slice(2) || 'local' : brainMachine || 'local';
  const machine = browsing ? browserMachine : brainMachine;
  const location = { scope: scopeNow, machine };
  const current = route.id || '';
  const host = app.get().serverInfo?.hostname || t('app.shell.cette_machine');
  const sources = [{ id: 'local', name: host, available: true }, ...machines];

  const loadSources = async () => {
    const revision = ++sourceRead.current;
    const [list, roles] = await Promise.all([get('/api/machines').catch(() => null), get('/api/machines/roles').catch(() => null)]);
    if (revision !== sourceRead.current) return;
    if (list) {
      const next = (list.machines || []).map(m => ({
        id: m.id, name: m.name || m.hostname || m.id, available: (m.modules || []).includes('files'),
      }));
      filesCache.machines = next;
      setMachines(next);
    }
    if (roles) {
      const nextBrain = roles.roles?.files || 'local';
      filesCache.brainMachine = nextBrain;
      setBrainMachine(nextBrain);
    }
    else setFailed(t('files.failed'));
  };
  useEffect(() => {
    loadSources();
    window.addEventListener('loom:changed', loadSources);
    return () => { sourceRead.current++; window.removeEventListener('loom:changed', loadSources); };
  }, []);
  const refresh = async (target = brainMachine, signal) => {
    if (!target) return;
    try {
      const result = await get('/api/files/tree' + fileQuery({ machine: target }), { signal });
      if (!signal?.aborted) {
        const next = { ...result, machine: target };
        filesCache.brain = next;
        setData(next);
        setFailed('');
      }
    } catch (e) {
      if (!signal?.aborted) setFailed(e.message || t('files.failed'));
    }
  };
  useEffect(() => {
    if (browsing || !brainMachine) return;
    const controller = new AbortController();
    const reload = () => refresh(brainMachine, controller.signal);
    reload();
    const timer = setInterval(() => { if (!document.hidden) reload(); }, 15000);
    return () => { controller.abort(); clearInterval(timer); };
  }, [browsing, brainMachine]);
  const brain = data?.machine === brainMachine ? data : null;
  useEffect(() => {
    if (browsing) {
      restored.current = true;
      saveSession({ scope: 'machine', machine, path: current });
      saveMachineState(machine, { file: current });
      return;
    }
    if (route.sub === 'n' || current) {
      restored.current = true;
      saveSession({ scope: 'brain', machine: '', path: current });
      if (current) save('loom.files.last.brain', current);
      return;
    }
    if (restored.current) return;
    const session = loadSession();
    if (session?.scope === 'machine' && session.machine) {
      restored.current = true;
      go('files', machineFilesRoute(session.machine), session.path || '');
      return;
    }
    if (!narrow && brain?.tree) {
      restored.current = true;
      const last = session?.scope === 'brain' ? session.path : load('loom.files.last.brain', '');
      if (last && hasFile(brain.tree, last)) openPath(location, last);
    }
  }, [current, browsing, machine, route.sub, !!brain]);

  const openBrain = () => {
    setSetup(false);
    const last = load('loom.files.last.brain', '');
    saveSession({ scope: 'brain', machine: '', path: last && brain?.tree && hasFile(brain.tree, last) ? last : '' });
    go('files', 'n', last && brain?.tree && hasFile(brain.tree, last) ? last : '');
  };
  const openMachine = id => {
    setSetup(false);
    const saved = loadMachineState(id);
    saveSession({ scope: 'machine', machine: id, path: saved.file || '' });
    go('files', machineFilesRoute(id), saved.file || '');
  };
  const chooseBrain = async (target, path, create = false) => {
    const root = await post('/api/files/root' + fileQuery({ machine: target }), { path, create });
    if (!root.ok) return toast(root.error || t('files.failed'), 'err');
    if (target !== brainMachine) {
      const result = await post('/api/machines/roles', { role: 'files', machine: target });
      if (!result.ok) return toast(result.error || t('files.failed'), 'err');
      sourceRead.current++;
      setBrainMachine(target);
    }
    setData(null);
    openBrain();
    void refresh(target);
    toast(t('files.brain_set', { path: root.root || path }));
  };
  const setBrain = async (rootDir, rel) => {
    const path = rootDir.replace(/[\\/]+$/, '') + '/' + rel;
    if (await confirm(t('files.use_as_brain'), path, { ok: t('files.use_folder') })) await chooseBrain(machine, path);
  };
  const reload = () => { loadSources(); return refresh(); };
  const header = (actions, reloadTree = reload) => html`<${Source} sources=${sources} scopeNow=${scopeNow} onBrain=${openBrain} onMachine=${openMachine}
    onRoot=${() => setSetup(true)} refresh=${reloadTree} actions=${actions} />`;
  const phoneHeader = narrow && !current && html`<header class="phone-title">
    <${BurgerButton} />
    <h1>${t('files.title')}</h1>
    ${!browsing && brain?.exists && !setup && html`
      <button type="button" class="icon-btn" aria-label=${t('files.new_folder')} onClick=${() => newFolder(location, '', reload)}><${Icon} n="folder" /></button>
      <button type="button" class="icon-btn phone-new" aria-label=${t('files.new_note')} onClick=${() => newNote(location, '', reload)}><${Icon} n="edit" /></button>
    `}
  </header>`;

  const ready = brain?.exists && !setup;
  // Sur ordinateur, l'arbre vit dans le panneau de la barre latérale.
  const tree = browsing
    ? html`<${MachineTree} key=${machine} current=${current} onSetBrain=${setBrain} header=${header} />`
    : ready ? html`<${Tree} key=${machine} data=${brain} current=${current} refresh=${reload} header=${header} phone=${narrow} />`
    : html`<nav class="fl-tree fl-source-only" aria-label=${t('files.title')}>${header(null)}</nav>`;
  return preactH(FileLocation.Provider, { value: location }, html`<div class=${cls('view files', narrow && 'narrow')}>
    ${phoneHeader}
    ${narrow ? (!current || (!browsing && !ready)) && tree
      : html`<${SidePortal} owner="files">${preactH(FileLocation.Provider, { value: location }, tree)}</${SidePortal}>`}
    ${browsing || ready ? current
      ? html`<${Viewer} key=${scopeNow + ':' + machine + ':' + current} path=${current} refresh=${reload} narrow=${narrow} />`
      : !narrow && (browsing ? html`<${Empty} icon="folder" title=${t('files.pick')} />` : html`<${FilesHome} data=${brain} refresh=${reload} />`)
      : brain || setup ? html`<${RootSetup} key=${machine} data=${brain} machine=${machine} sources=${sources} apply=${chooseBrain} onCancel=${setup && brain?.exists ? openBrain : undefined} />`
      : html`<div class="fl-body">${failed ? html`<${Empty} icon="alert" title=${t('files.failed')} text=${failed}><button class="btn" onClick=${reload}>${t('common.refresh')}</button></${Empty}>` : html`<span class="spinner"></span>`}</div>`}
  </div>`);
}
