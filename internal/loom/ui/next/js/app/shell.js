import { shortVersion } from '../core/version.js';
import { t, locale } from '../core/i18n.js';
// Coquille : barre latérale avec bascule de mode Discussion / Agents (façon
// Claude Desktop), recherche + nouvelle session côte à côte, navigation et sessions filtrées par mode.
import { html, useStore, useEffect } from '../core/lib.js';
import { Icon, LoomMark } from '../ui/icons.js';
import { Seg } from '../ui/controls.js';
import { app, go, engineState, setWorkspaceMode } from '../core/state.js';
import { engineLabel } from '../core/engine-kinds.js';
import { newDiscussion } from '../features/chat/engine.js';
import { NAV_ITEMS } from './routes.js';
import { groupOf } from './sections.js';
import { Activity } from './activity.js';
import { loomApprovals } from './approvals.js';
import { openPalette } from './palette.js';
import { Sessions } from './sessions.js';
import { agents, blocking } from '../features/agents/store.js';

const CHAT_ONLY = new Set(['chat', 'local', 'cloud', 'voice', 'jarvis', 'engines', 'tools', 'harnesses']);
const AGENT_ONLY = new Set(['agents', 'files', 'connections', 'terminals']);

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
  return html`<button class="engine-card side-engine" onClick=${() => go('engines')} aria-label=${t('app.shell.moteur_local') + label}>
    <span class="side-engine-top"><i class=${'dot ' + st.tone}></i><span>${label}</span>${linked && html`<em>${engineLabel(status.engine_kind)}</em>`}</span>
    ${meters.map(([name, used, total]) => html`<span class="side-engine-meter" key=${name}>
      <small>${name}</small><span class="gauge"><i style=${{ width: Math.min(100, Math.round(used * 100 / total)) + '%' }}></i></span>
      <em>${gb(used)} / ${gb(total)}${t('common.units.gb')}</em></span>`)}
  </button>`;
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

export function Sidebar() {
  const { route, serverInfo, mode } = useStore(app, s => ({ route: s.route, serverInfo: s.serverInfo, mode: s.workspaceMode }));
  const waiting = useStore(agents, s => s.approvals.filter(blocking).length + s.policy.length)
    + useStore(loomApprovals, s => s.items.length + s.discussions.length);
  const dev = /-dev|edge/.test((serverInfo && serverInfo.version) || '');
  const navItems = NAV_ITEMS.filter(r => r.mode === 'both' || r.mode === mode);
  const switchMode = next => {
    setWorkspaceMode(next);
    if (next === 'agents') {
      if (CHAT_ONLY.has(route.section)) go('agents', 'new');
    } else if (AGENT_ONLY.has(route.section)) {
      go('chat');
    }
  };
  const startNew = () => {
    if (mode === 'agents') go('agents', 'new');
    else newDiscussion();
  };
  const isNavActive = r => r.id === 'agents'
    ? route.section === 'agents' && !['s', 'new', 'grid'].includes(route.sub)
    : groupOf(route.section)?.id === r.id;
  return html`<aside class="side" aria-label="${t("app.shell.navigation")}">
    <div class="brand"><b><${LoomMark} />${t("app.shell.loom")}</b>
      <span class="brand-acts"><${Activity} /></span></div>
    <div class="side-mode">
      <${Seg} value=${mode} size="sm" onChange=${switchMode} label=${t('side.mode_label')} options=${[
        { value: 'chat', label: html`<${Icon} n="chat" /><span>${t('side.mode_chat')}</span>` },
        { value: 'agents', label: html`<${Icon} n="agent" /><span>${t('side.mode_agents')}</span>` },
      ]} />
    </div>
    <div class="side-search-row">
      <button type="button" class="side-search" aria-label="${t("app.shell.rechercher")}" title="${t("app.shell.rechercher_ctrl_k")}" onClick=${openPalette}>
        <${Icon} n="search" /><span>${t("app.shell.rechercher")}…</span>
      </button>
      <button type="button" class="icon-btn side-new-btn" aria-label="${t("side.new_session")}" title="${t("side.new_session")}" onClick=${startNew}>
        <${Icon} n="compose" />
      </button>
    </div>
    <nav class="nav" key=${mode}>${navItems.map(r => html`<a href=${r.home?.[mode] ? '#/' + r.home[mode] : r.href} aria-current=${isNavActive(r) ? 'page' : undefined}><${Icon} n=${r.nav.icon} /><span>${r.nav.label}</span>${r.id === 'agents' && waiting > 0 && html`<em class="nav-n" title=${t('agents.cc.waiting')}>${waiting}</em>`}</a>`)}
      ${mode === 'chat' && waiting > 0 && html`<a href="#/inbox" aria-current=${route.section === 'inbox' ? 'page' : undefined}><${Icon} n="inbox" /><span>${t('mobile.inbox')}</span><em class="nav-n">${waiting}</em></a>`}
    </nav>
    <${Sessions} mode=${mode} />
    <div class="side-foot">
      ${mode === 'chat' && html`<${EngineCard} />`}
      <div class="me">
        <span class="who"><b>${(serverInfo && serverInfo.hostname) || t("app.shell.cette_machine")}</b><small title=${serverInfo && serverInfo.version || ''}>${serverInfo && serverInfo.version ? 'Loom ' + shortVersion(serverInfo.version) + (dev ? ' · ' + t('side.channel_dev') : '') : 'Loom'}</small></span>
        <a class="icon-btn" href="#/settings" aria-label="${t("app.shell.reglages")}" title="${t("app.shell.reglages")}" aria-current=${route.section === 'settings' ? 'page' : undefined}><${Icon} n="gear" /></a>
      </div>
    </div>
  </aside>`;
}
