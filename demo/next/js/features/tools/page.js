// Outils : ce que l'IA peut utiliser pendant une discussion (recherche web,
// outils MCP…). Même présentation que Connexions côté agents : une carte par
// outil, sa fiche s'ouvre dans le panneau latéral.
import { html, useState, useEffect } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { get } from '../../core/api.js';
import { usePhone } from '../../core/viewport.js';
import { Drawer } from '../../ui/drawer.js';
import { Switch } from '../../ui/controls.js';
import { Card } from '../connections/page.js';
import { Internet } from '../settings/page.js';
import { toolOn, setToolOn } from '../chat/composer.js';

const TOOLS = () => [
  { id: 'internet', icon: 'globe', name: t('tools.web.name'), description: t('tools.web.desc') },
  { id: 'mcp', icon: 'plug', name: t('tools.mcp.name'), description: t('tools.mcp.desc') },
];

function DefaultSwitch({ id }) {
  const [on, setOn] = useState(() => toolOn(id));
  return html`<label class="tools-default">
    <span><b>${t('tools.default')}</b><small>${t('tools.default_hint')}</small></span>
    <${Switch} label=${t('tools.default')} checked=${on} onChange=${v => { setToolOn(id, v); setOn(v); }} />
  </label>`;
}

function McpDetail() {
  const [servers, setServers] = useState(null);
  useEffect(() => { get('/api/mcp').then(r => setServers(r?.servers || [])).catch(() => setServers([])); }, []);
  return html`<div class="cx-detail">
    <p class="muted">${t('tools.mcp.detail')}</p>
    <${DefaultSwitch} id="mcp" />
    ${servers && html`<p class="muted">${servers.length ? t('tools.mcp.count', { n: servers.length }) : t('tools.mcp.none')}</p>`}
    <a class="btn sm" href="#/connections">${t('tools.mcp.manage')}</a>
  </div>`;
}

export function ToolsPage() {
  const phone = usePhone();
  const [open, setOpen] = useState(null);
  const tools = TOOLS();
  const current = tools.find(x => x.id === open);
  return html`<div class="view page"><div class="page-in cx-page">
    <div class="page-head cx-head">
      <div>${!phone && html`<h1>${t('tools.title')}</h1>`}<p>${t('tools.lead')}</p></div>
    </div>
    <section class="cx-group">
      <div class="cx-grid">
        ${tools.map(x => html`<${Card} key=${x.id} icon=${x.icon} name=${x.name} description=${x.description}
          meta=${toolOn(x.id) ? t('tools.on_default') : t('tools.off_default')} onOpen=${() => setOpen(x.id)} />`)}
      </div>
    </section>
    ${current && html`<${Drawer} title=${current.name} onClose=${() => setOpen(null)}>
      ${current.id === 'internet' ? html`<div class="cx-detail"><p class="muted">${t('tools.web.detail')}</p><${DefaultSwitch} id="internet" /><div class="set-body"><${Internet} /></div></div>`
        : html`<${McpDetail} />`}
    </${Drawer}>`}
  </div></div>`;
}
