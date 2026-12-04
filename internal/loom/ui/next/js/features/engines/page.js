// Page Moteurs en trois onglets : les moteurs installés (celui qui sert et
// les autres, prêts à prendre le relais), la bibliothèque des moteurs à
// installer ou lier, et l'API compatible OpenAI.
import { html, useEffect, useState, useStore, cls } from '../../core/lib.js';
import { getLang, t } from '../../core/i18n.js';
import { get } from '../../core/api.js';
import { app, go, engineState, refreshStatus } from '../../core/state.js';
import { SectionTabs } from '../../app/sections.js';
import { Icon } from '../../ui/icons.js';
import { Menu, OverflowMenu, Empty } from '../../ui/controls.js';
import { Drawer } from '../../ui/drawer.js';
import { toast } from '../../ui/dialog.js';
import { DirectEngineForm, Engine, ModelDirs } from '../settings/page.js';
import { ApiSettings } from '../settings/api.js';
import { useVllm, VllmEngine, ownsVllm } from '../settings/vllm.js';
import { controlEngine, observedDirectEngine, serverActivity, useEngineServer } from '../local/page.js';
import { CatalogManager, EngineCatalog } from '../local/engines.js';
import { EngineDeployment } from '../local/deploy.js';
import { EngineMemory, EngineSlots, EngineRecent } from '../local/service.js';
import { LocationRow } from '../machines/panes.js';
import { HardwareMeters } from './meters.js';
import { kindLabel, linkedEngineActive, linkedFacts, removeLink, renameLink, useBuild, useEngineDetails, useEngineInventory, useLink } from './inventory.js';

const modelName = name => String(name || '').split('/').pop().replace(/\.gguf$/i, '');

// Les informations d'un moteur en lignes « libellé · valeur ».
const Facts = ({ facts }) => facts.length > 0 && html`<dl class="engine-facts">
  ${facts.map(([label, value]) => html`<div key=${label}><dt>${label}</dt><dd>${value}</dd></div>`)}
</dl>`;

// Ce qu'est une build et à quoi elle sert.
function buildLines(b) {
  const what = b.family === 'prismml-llama.cpp' ? t('engines.family.prism') : b.family === 'ik_llama.cpp' ? t('engines.family.ik')
    : t(b.origin === 'compiled' ? 'engines.origin.compiled' : 'engines.origin.prebuilt');
  const role = b.isDefault ? t('engines.role.default') : b.presets.length ? '' : t('engines.role.unused');
  const used = b.presets.length ? t('engines.role.presets', { names: b.presets.join(', ') }) : '';
  return [[what, role, used].filter(Boolean).join(' · '), b.short];
}

// Le moteur qui sert les discussions : état, modèle, mémoire et commandes.
function CurrentEngine({ node, builds }) {
  const status = useStore(app, s => s.status);
  const unavailable = useStore(app, s => s.unavailable?.status);
  const server = useEngineServer();
  const v = useVllm();
  const sglang = useVllm('sglang');
  const mlx = useVllm('mlx');
  const direct = observedDirectEngine(node, status);
  const managed = ownsVllm(direct, v.x) ? v : direct?.managed === 'sglang' ? sglang : direct?.managed === 'mlx' ? mlx : null;
  const linked = direct && !managed;
  const [drawer, setDrawer] = useState('');
  const [log, setLog] = useState(null);
  const [acting, setActing] = useState(false);
  const x = managed?.x;
  const kind = kindLabel(direct?.kind || status?.engine_kind || server?.engine_kind);
  const running = linked ? !!direct.reachable : x?.running ?? status?.active;
  const starting = x ? x.job === 'start' : running && !linked && !status?.health;
  const error = x ? x.error || x.auto_update?.last_error : status?.load_error;
  const tone = unavailable || starting ? 'amber' : error ? 'red' : running ? 'green' : engineState(status).tone;
  const state = unavailable ? t('models.engine.unavailable') : error ? t('core.state.erreur_de_chargement')
    : starting ? t('models.engine.starting') : running ? (linked ? t('common.reachable') : t('local.page.pret')) : t('local.page.arrete');
  const host = direct?.hostname || node?.hostname || status?.hostname;
  const details = useEngineDetails(linked);
  const model = modelName(x?.model || status?.preset_name || status?.model_name || direct?.model);
  const ctx = status?.ctx || node?.ctx;
  const build = !linked && !x && (builds || []).find(b => b.isDefault);
  const detail = [state, model].filter(Boolean);
  const facts = linked ? linkedFacts(details) : [
    [t('engines.fact.build'), build && [build.name, buildLines(build)[1]].join(' · ')],
    [t('engines.fact.context'), ctx > 0 && t('engines.context', { n: new Intl.NumberFormat(getLang()).format(ctx) })],
    [t('engines.fact.activity'), running && !x && serverActivity(server).join(' · ')],
  ].filter(([, value]) => value);
  const title = linked && details?.name ? details.name : kind;
  const act = async action => {
    setActing(true);
    try {
      if (managed) {
        if (action === 'stop') await managed.act({ action });
        else if (model) await managed.start(x?.model || model);
      } else await controlEngine(action);
    } finally { setActing(false); }
  };
  const showLog = async () => {
    try { setLog(x ? x.log || '' : (await get('/api/service/log?n=200')).log || ''); }
    catch (e) { toast(e.message, 'err'); }
  };
  const menu = [
    ...(!linked && running ? [{ label: t('local.page.redemarrer'), run: () => act('restart') }] : []),
    ...(!linked ? [{ label: t('models.engine.show_log'), run: showLog }] : []),
    ...(!linked ? [{ label: t('engines.tuning'), run: () => setDrawer('tuning') }] : []),
    { label: t('engines.model_dirs'), run: () => setDrawer('dirs') },
  ];
  return html`<section class="models-group" aria-labelledby="engine-current">
    <div class="models-section-head"><h2 id="engine-current">${t('engines.current')}</h2></div>
    <div class="models-card">
      <div class="models-row engine-current">
        <i class=${cls('dot', tone)} aria-hidden="true"></i>
        <div class="models-row-main">
          <b>${host ? t('models.engine.on_host', { engine: title, host }) : title}</b>
          <small>${[linked && title !== kind && kind, ...detail].filter(Boolean).join(' · ')}</small>
        </div>
        <${HardwareMeters} />
        <div class="models-actions">
          ${!linked && (running || x?.job === 'start'
            ? html`<button class="btn sm" disabled=${acting || unavailable} onClick=${() => act('stop')}>${t('local.page.arreter')}</button>`
            : html`<button class="btn sm primary" disabled=${acting || unavailable || !status || managed && !model} onClick=${() => act('start')}>${t('local.page.demarrer')}</button>`)}
          <${OverflowMenu} label=${t('models.row.actions', { name: kind })} items=${menu} />
        </div>
      </div>
      ${facts.length > 0 && html`<div class="models-row engine-facts-row"><${Facts} facts=${facts} /></div>`}
      <${LocationRow} node=${node} />
    </div>
    ${error && html`<div class="alert red"><${Icon} n="alert" /><span>${error}</span></div>`}
    ${log !== null && html`<${Drawer} title=${t('local.page.journal_du_moteur')} onClose=${() => setLog(null)}><pre class="log mono">${log || t('local.page.journal_vide')}</pre></${Drawer}>`}
    ${drawer === 'tuning' && html`<${Drawer} title=${t('engines.tuning')} onClose=${() => setDrawer('')}>
      <div class="engine-drawer">
        <${EngineMemory} local=${node?.direct}><${EngineSlots} server=${server} /></${EngineMemory}>
        ${managed && html`<${VllmEngine} v=${managed} />`}
      </div>
    </${Drawer}>`}
    ${drawer === 'dirs' && html`<${Drawer} title=${t('engines.model_dirs')} onClose=${() => setDrawer('')}><div class="engine-drawer"><${ModelDirs} /></div></${Drawer}>`}
  </section>`;
}

// Tous les moteurs prêts à servir, groupés par machine.
function InstalledEngines({ inventory, onAdd }) {
  const { builds, links, catalog, status, node, loaded, error } = inventory;
  const [busy, setBusy] = useState('');
  const [manage, setManage] = useState(null);
  const run = async (id, action) => {
    setBusy(id);
    try { if (await action()) await inventory.reload(); } finally { setBusy(''); }
  };
  const linked = linkedEngineActive(status) || node?.direct && !node.managed;
  const llamaRunning = !linked && !!status?.active && !status?.engine_managed;
  const host = node && !node.direct ? node.hostname : app.get().serverInfo?.hostname || t('app.shell.cette_machine');
  // Un fork de llama.cpp installé par Loom est déjà listé avec ses builds :
  // il n'a pas de seconde ligne, sa gestion passe par le menu de la build.
  const forkOf = e => builds.find(b => b.path === e.binary || b.family === e.id);
  const others = (catalog?.engines || []).filter(e => e.id !== 'llama.cpp' && (e.installed || e.job)
    && !links.some(p => p.kind === e.id) && !forkOf(e));
  const forks = (catalog?.engines || []).filter(e => e.installed && forkOf(e));
  const rows = [
    ...builds.map(b => ({ ...b, host, active: llamaRunning && b.isDefault })),
    ...others.map(e => ({ type: 'catalog', id: 'catalog:' + e.id, name: kindLabel(e.id), kind: e.id, item: e, host })),
    ...links,
  ];
  const hosts = [...new Set(rows.map(r => r.host))];
  const row = r => {
    const lines = r.type === 'llama' ? buildLines(r)
      : r.type === 'catalog' ? [[r.item.version, r.item.job && t('settings.page.installation_en_cours')].filter(Boolean).join(' · '), r.item.binary]
        : [[kindLabel(r.kind), modelName(r.served_model || r.model)].filter(Boolean).join(' · '), !r.machine && r.url?.replace(/^https?:\/\//, '')];
    const fork = r.type === 'llama' && forks.find(e => e.binary === r.path || e.id === r.family);
    const items = r.type === 'link' ? [
      { label: t('engines.rename'), run: () => run(r.id, () => renameLink(r)) },
      '-', { label: t('settings.page.retirer'), icon: 'trash', danger: true, run: () => run(r.id, () => removeLink(r)) },
    ] : r.type === 'llama' && r.isDefault && r.family === 'llama.cpp' ? [{ label: t('engines.manage'), run: () => setManage({ type: 'llama' }) }]
      : fork ? [{ label: t('engines.manage'), run: () => setManage({ type: 'catalog', item: fork }) }] : [];
    const binary = r.type === 'catalog' && r.item.binary && !builds.some(b => b.path === r.item.binary);
    const use = r.type === 'llama' ? () => run(r.id, () => useBuild(r)) : r.type === 'link' ? () => run(r.id, () => useLink(r))
      : binary ? () => run(r.id, () => useBuild({ name: r.name, path: r.item.binary, isDefault: false })) : null;
    return html`<div class="models-row engine-instance" key=${r.id}>
      <div class="models-row-main">
        <b>${r.name}</b>
        ${lines.filter(Boolean).map((line, i) => html`<small key=${i} class=${cls(i > 0 && 'engine-path')} title=${i > 0 ? r.path || r.url || '' : ''}>${line}</small>`)}
      </div>
      <div class="models-actions">
        ${r.active ? html`<span class="engine-state">${t('engines.serving')}</span>` : use && html`<button class="btn sm" disabled=${!!busy} onClick=${use}>${busy === r.id ? html`<span class="spinner"></span>` : t('local.page.utiliser')}</button>`}
        ${r.type === 'catalog' && html`<button class="btn sm" onClick=${() => setManage({ type: 'catalog', item: r.item })}>${t('engines.manage')}</button>`}
        ${items.length > 0 && html`<${OverflowMenu} label=${t('models.row.actions', { name: r.name })} items=${items} disabled=${!!busy} />`}
      </div>
    </div>`;
  };
  return html`<section class="models-group" aria-labelledby="engine-installed">
    <div class="models-section-head spread"><h2 id="engine-installed">${t('engines.installed')}</h2>
      <${AddEngine} onAdd=${onAdd} /></div>
    ${!loaded ? html`<div class="skeleton models-loading"></div>`
      : !rows.length ? html`<div class="models-card"><${Empty} icon="server" title=${t('engines.none_installed')} text=${t('engines.none_installed_hint')}>
          <a class="btn" href="#/engines/library">${t('engines.tabs.library')}</a></${Empty}></div>`
      : hosts.map(h => html`<div class="models-card engine-host" key=${h}>
          <div class="models-row engine-host-head"><h3>${h}</h3></div>
          ${rows.filter(r => r.host === h).map(row)}
        </div>`)}
    ${error && html`<p class="note models-warning" role="status">${t('engines.unavailable')}</p>`}
    ${manage && html`<${Drawer} title=${manage.type === 'llama' ? 'llama.cpp' : kindLabel(manage.item.id)} onClose=${() => { setManage(null); inventory.reload(); }}>
      <div class="engine-drawer">${manage.type === 'llama' ? html`<${Engine} />` : html`<${CatalogManager} item=${manage.item} onChanged=${inventory.reload} local=${!node || !!manage.item.installed} />`}</div>
    </${Drawer}>`}
  </section>`;
}

function AddEngine({ onAdd }) {
  const [anchor, setAnchor] = useState(null);
  return html`<button class="btn sm" aria-haspopup="menu" aria-expanded=${!!anchor} onClick=${e => setAnchor(e.currentTarget)}><${Icon} n="plus" />${t('engines.add')}</button>
    ${anchor && html`<${Menu} anchor=${anchor} label=${t('engines.add')} onClose=${() => setAnchor(null)} items=${[
      { label: t('engines.add_install'), run: () => go('engines', 'library') },
      { label: t('engines.add_link'), run: () => onAdd('link') },
    ]} />`}`;
}

function InstalledTab({ node }) {
  const inventory = useEngineInventory();
  const [adding, setAdding] = useState('');
  return html`
    <${CurrentEngine} key=${node?.url || 'local'} node=${node} builds=${inventory.builds} />
    <${InstalledEngines} inventory=${inventory} onAdd=${setAdding} />
    ${adding === 'link' && html`<${Drawer} title=${t('engines.add_link')} onClose=${() => setAdding('')}>
      <${DirectEngineForm} registry names=${inventory.links.map(p => p.name)} onDone=${saved => { setAdding(''); if (saved) inventory.reload(); }} />
    </${Drawer}>`}`;
}

function LibraryTab({ node, route }) {
  const install = route.sub === 'install';
  return html`<${EngineDeployment} key=${route.sub + '/' + route.id} initialMachine=${install && route.id || 'local'}>
    ${({ setup, busy, target, selectEngine, activate, job }) => html`<${EngineCatalog} node=${node} setup=${setup} setupOpen=${install}
      deployBusy=${busy} activateManaged=${activate} deployTarget=${target} selectEngine=${selectEngine} job=${job} />`}
  </${EngineDeployment}>`;
}

function ApiTab() {
  const server = useEngineServer();
  return html`<${ApiSettings} server=${server}><${EngineRecent} server=${server} /></${ApiSettings}>`;
}

export function EnginesPage({ route }) {
  const node = useStore(app, s => s.engineNode);
  useEffect(() => { refreshStatus(); }, []);
  const tab = route.sub === 'library' || route.sub === 'install' ? 'library' : route.sub === 'api' ? 'api' : 'installed';
  return html`<div class="view page models-page" key=${tab}><div class="page-in models-layout models-engine-layout">
    <${SectionTabs} />
    <h1 class="sr">${{ library: t('engines.tabs.library'), api: t('engines.tabs.api') }[tab] || t('engines.tabs.installed')}</h1>
    ${tab === 'library' ? html`<${LibraryTab} node=${node} route=${route} />`
      : tab === 'api' ? html`<${ApiTab} />`
        : html`<${InstalledTab} node=${node} />`}
  </div></div>`;
}
