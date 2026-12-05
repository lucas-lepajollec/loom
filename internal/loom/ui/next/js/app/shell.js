import { shortVersion } from '../core/version.js';
import { t, locale } from '../core/i18n.js';
// Coquille : barre d'icônes avec toutes les pages, puis un panneau dont le
// titre choisit le mode (Discussion / Agents, façon Codex) et dont le contenu
// suit la page : sessions, terminaux ou arbre des fichiers.
import { html, useStore, useEffect, useState } from '../core/lib.js';
import { Icon, LoomMark } from '../ui/icons.js';
import { Menu } from '../ui/controls.js';
import { app, go, engineState, setWorkspaceMode, WORKSPACE_MODES } from '../core/state.js';
import { engineLabel } from '../core/engine-kinds.js';
import { newDiscussion } from '../features/chat/engine.js';
import { NAV_ITEMS } from './routes.js';
import { groupOf } from './sections.js';
import { Activity } from './activity.js';
import { loomApprovals } from './approvals.js';
import { openPalette } from './palette.js';
import { Sessions } from './sessions.js';
import { agents, blocking } from '../features/agents/store.js';
import { openTerminalWith } from '../features/terminals/page.js';
import { TerminalList } from './side-terminals.js';
import { SLOT_ID } from './side-slot.js';
import { unloadAll } from '../features/local/unload.js';

// Carte du moteur en mode Discussion : ce qui sert les discussions, la
// mémoire vidéo et la mémoire vive de la machine d'inférence.
function EngineCard() {
  const { status, gpus, ram } = useStore(app, s => ({ status: s.status, gpus: s.gpus, ram: s.ram }));
  const st = engineState(status), g = (gpus || [])[0];
  const gb = n => (n / 1024).toLocaleString(locale(), { maximumFractionDigits: 1, minimumFractionDigits: 1 });
  const meters = [
    g?.total > 0 && Number.isFinite(g.used) && ['GPU', g.used, g.total],
    ram?.total > 0 && ['RAM', ram.used, ram.total],
  ].filter(Boolean);
  const linked = status?.engine_direct && !status.engine_managed;
  const label = linked && status.health ? String(status.model_name || status.model || '').replace(/\.gguf$/i, '') : st.label;
  // Un moteur lié peut tenir la carte sans être le moteur actif (une
  // discussion l'a chargé) : la carte occupée suffit pour proposer d'éjecter.
  const busyGpu = g?.total > 0 && g.used / g.total > 0.25;
  const loaded = busyGpu || status?.active && status.health && !status.load_error && (status.model || status.via_api);
  return html`<div class="side-engine-wrap"><button class="engine-card side-engine" onClick=${() => go('engines')} aria-label=${t('app.shell.moteur_local') + label}>
    <span class="side-engine-top"><i class=${'dot ' + st.tone}></i><span>${label}</span>${linked && html`<em>${engineLabel(status.engine_kind)}</em>`}${loaded && html`<i class="side-engine-gap"></i>`}</span>
    ${meters.map(([name, used, total]) => html`<span class="side-engine-meter" key=${name}>
      <small>${name}</small><span class="gauge"><i style=${{ width: Math.min(100, Math.round(used * 100 / total)) + '%' }}></i></span>
      <em>${gb(used)} / ${gb(total)}${t('common.units.gb')}</em></span>`)}
  </button>${loaded && html`<button type="button" class="side-engine-unload" title=${t('local.page.decharger_le_modele')} aria-label=${t('local.page.decharger_le_modele')}
    onClick=${() => unloadAll()}><${Icon} n="eject" /></button>`}</div>`;
}

export function useShortcuts(phone) {
  useEffect(() => {
    const key = e => {
      const mod = e.metaKey || e.ctrlKey, k = e.key.toLowerCase();
      if (mod && !e.shiftKey && k === 'k') { e.preventDefault(); openPalette(); }
      else if (mod && e.shiftKey && k === 'o') {
        e.preventDefault();
        if (phone) agents.set({ creating: { type: 'chat' } });
        else if (app.get().workspaceMode === 'agents') go('agents', 'new');
        else newDiscussion();
      }
    };
    addEventListener('keydown', key); return () => removeEventListener('keydown', key);
  }, [phone]);
}

const RAIL_ORDER = ['top', 'chat', 'agents', 'end'];
const MODE_ICON = { chat: 'chat', agents: 'agent' };
const MODE_LABEL = { chat: () => t('side.mode_chat'), agents: () => t('side.mode_agents') };
const modeLabel = m => MODE_LABEL[m]();

// Barre d'icônes : toutes les pages, tout le temps, quel que soit le mode.
function Rail({ route, waiting, serverInfo }) {
  const isActive = r => r.id === 'agents'
    ? route.section === 'agents' && !['s', 'new', 'grid'].includes(route.sub)
    : r.id === 'machines' ? ['machines', 'terminals', 'workspaces'].includes(route.section)
    : groupOf(route.section)?.id === r.id;
  const groups = RAIL_ORDER.map(k => NAV_ITEMS.filter(r => r.rail === k)).filter(g => g.length);
  const host = (serverInfo && serverInfo.hostname) || t('app.shell.cette_machine');
  const version = serverInfo?.version || '';
  const dev = /-dev|edge/.test(version);
  return html`<nav class="side-rail" aria-label=${t('app.shell.navigation')}>
    <a class="rail-brand" href="#/chat" aria-label=${t('app.shell.loom')}><${LoomMark} /></a>
    ${groups.map((g, i) => html`${i > 0 && html`<i class="rail-sep" aria-hidden="true"></i>`}${g.map(r => html`<a class="rail-btn" href=${r.href} key=${r.id}
      aria-current=${isActive(r) ? 'page' : undefined} aria-label=${r.nav.label} data-tip=${r.nav.label}><${Icon} n=${r.nav.icon} />
      ${r.id === 'agents' && waiting > 0 && html`<em class="rail-n" title=${t('agents.cc.waiting')}>${waiting}</em>`}</a>`)}`)}
    <span class="grow"></span>
    ${waiting > 0 && html`<a class="rail-btn" href="#/inbox" aria-current=${route.section === 'inbox' ? 'page' : undefined} aria-label=${t('mobile.inbox')} data-tip=${t('mobile.inbox')}><${Icon} n="inbox" /><em class="rail-n">${waiting}</em></a>`}
    <span class="rail-act"><${Activity} /></span>
    <a class="rail-btn" href="#/settings" aria-label=${t('app.shell.reglages')} data-tip=${t('app.shell.reglages')} aria-current=${route.section === 'settings' ? 'page' : undefined}><${Icon} n="gear" /></a>
    <span class="rail-me" title=${host + (version ? ' · Loom ' + shortVersion(version) + (dev ? ' · ' + t('side.channel_dev') : '') : '')}>${host.slice(0, 2).toUpperCase()}</span>
  </nav>`;
}

// Ce que montre le panneau : la page d'abord (terminaux, fichiers), sinon les
// sessions du mode choisi.
const panelFor = (route, mode) => route.section === 'files' ? 'files'
  : ['machines', 'terminals', 'workspaces'].includes(route.section) ? 'terminals'
  : mode;
const PANEL_TITLE = { files: () => t('files.title'), terminals: () => t('terminals.page.terminaux') };

export function Sidebar() {
  const { route, serverInfo, mode } = useStore(app, s => ({ route: s.route, serverInfo: s.serverInfo, mode: s.workspaceMode }));
  const waiting = useStore(agents, s => s.approvals.filter(blocking).length + s.policy.length)
    + useStore(loomApprovals, s => s.items.length + s.discussions.length);
  const [anchor, setAnchor] = useState(null);
  const panel = panelFor(route, mode);
  const own = PANEL_TITLE[panel];
  const switchMode = next => {
    setWorkspaceMode(next);
    // Depuis une page qui a son propre panneau, choisir un mode y emmène.
    if (own) next === 'agents' ? go('agents', 'new') : go('chat');
  };
  const startNew = () => {
    if (panel === 'terminals') openTerminalWith({});
    else if (mode === 'agents') go('agents', 'new');
    else newDiscussion();
  };
  const newLabel = panel === 'terminals' ? t('terminals.page.nouveau_terminal') : mode === 'agents' ? t('side.new_session') : t('app.shell.nouvelle_discussion');
  return html`<div class="side-wrap">
    <${Rail} route=${route} waiting=${waiting} serverInfo=${serverInfo} />
    <aside class="side" aria-label=${own ? own() : modeLabel(mode)}>
      <div class="side-title-row">
        <button type="button" class="side-title" aria-haspopup="menu" aria-expanded=${anchor ? 'true' : 'false'} onClick=${e => setAnchor(e.currentTarget)}>
          <span>${own ? own() : modeLabel(mode)}</span><${Icon} n="chevron" /></button>
        <span class="grow"></span>
        <button type="button" class="icon-btn" aria-label=${t('app.shell.rechercher')} title=${t('app.shell.rechercher_ctrl_k')} onClick=${openPalette}><${Icon} n="search" /></button>
        ${anchor && html`<${Menu} anchor=${anchor} label=${t('side.mode_label')} onClose=${() => setAnchor(null)}
          items=${WORKSPACE_MODES.map(m => ({ label: modeLabel(m), icon: MODE_ICON[m], selected: !own && m === mode, run: () => switchMode(m) }))} />`}
      </div>
      ${panel !== 'files' && html`<button type="button" class="side-new-row" onClick=${startNew}><${Icon} n=${panel === 'terminals' ? 'plus' : 'compose'} /><span>${newLabel}</span></button>`}
      ${panel === 'files' ? html`<div class="side-slot" id=${SLOT_ID} key="slot"></div>`
        : panel === 'terminals' ? html`<${TerminalList} />`
        : html`<${Sessions} mode=${mode} />`}
      ${panel === 'chat' && html`<div class="side-foot"><${EngineCard} /></div>`}
    </aside>
  </div>`;
}
