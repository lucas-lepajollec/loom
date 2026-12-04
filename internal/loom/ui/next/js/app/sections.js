// Pages de la barre latérale : les modèles, la gestion des agents, les
// machines, les fichiers du second cerveau, l'activité et les connexions. Les pages d'un même groupe partagent une rangée
// d'onglets ; les sessions elles-mêmes sont dans la liste en dessous.
import { html, useStore } from '../core/lib.js';
import { t } from '../core/i18n.js';
import { app } from '../core/state.js';
import { usePhone } from '../core/viewport.js';
import { TabNav } from '../ui/tabnav.js';

export const GROUPS = [
  { id: 'engines', icon: 'server', mode: 'chat', get label() { return t('engines.title'); }, tabs: [
    ['engines', () => t('engines.tabs.installed')],
    ['engines/library', () => t('engines.tabs.library')],
    ['engines/api', () => t('engines.tabs.api')],
  ] },
  { id: 'local', icon: 'chip', mode: 'chat', get label() { return t('chat.picker.local'); }, tabs: [
    ['local', () => t('local.page.bibliotheque')],
    ['local/hub', () => t('local.page.hub')],
    ['voice', () => t('voice.title')],
    ['jarvis'],
  ] },
  { id: 'cloud', icon: 'cloud', mode: 'chat', get label() { return t('app.routes.cloud'); }, tabs: [['cloud', () => t('app.routes.cloud')]] },
  { id: 'agents', icon: 'agent', mode: 'agents', get label() { return t('agents.title'); }, tabs: [['agents', () => t('agents.title')]] },
  { id: 'machines', icon: 'server', mode: 'agents', get label() { return t('settings.page.machines'); }, tabs: [['machines', () => t('settings.page.machines')]] },
  { id: 'files', icon: 'folder', mode: 'agents', get label() { return t('files.title'); }, tabs: [['files', () => t('files.title')]] },
  { id: 'activity', icon: 'chart', mode: 'both', get label() { return t('app.groups.activity'); }, tabs: [['quotas', () => t('quotas.title')], ['usage', () => t('app.routes.usage')], ['market', () => t('market.title')]] },
  // Skills et MCP communs à tous les agents de la machine, pas seulement à Codeman.
  { id: 'connections', icon: 'plug', mode: 'agents', get label() { return t('agents.links.title'); }, tabs: [['connections', () => t('agents.links.title')]] },
];

export const groupOf = section => GROUPS.find(g => g.tabs.some(([id]) => id === section));

export function SectionTabs() {
  const { section, sub } = useStore(app, s => ({ section: s.route.section, sub: s.route.sub }));
  const phone = usePhone();
  const group = groupOf(section);
  const tabs = group ? group.tabs.filter(([, label]) => label) : [];
  if (tabs.length < 2) return null;
  // Un onglet peut viser une sous-page (« local/hub ») : il l'emporte alors.
  const exact = section === 'engines' && sub === 'install' ? 'engines/library' : section + (sub ? '/' + sub : '');
  const phoneChips = phone && group.id === 'local';
  const here = tabs.some(([id]) => id === exact) ? exact : phoneChips && section === 'jarvis' ? 'voice' : section;
  return html`<${TabNav} id=${group.id} label=${group.label} phoneChips=${phoneChips}
    tabs=${tabs.map(([id, label]) => ({ href: '#/' + id, label: label(), current: id === here }))} />`;
}

// Une page de groupe qui accueille un ancien panneau des réglages.
export function GroupPage({ title, lead, children }) {
  return html`<div class="view page"><div class="page-in">
    <${SectionTabs} />
    <div class="page-head"><div><h1>${title}</h1>${lead && html`<p>${lead}</p>`}</div></div>
    <div class="set-body">${children}</div>
  </div></div>`;
}
