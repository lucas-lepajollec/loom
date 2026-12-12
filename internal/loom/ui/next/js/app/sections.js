// Navigation groups for Loom v2: unified Homelab & AI-stack Control Hub.
import { html, useStore } from '../core/lib.js';
import { t } from '../core/i18n.js';
import { app } from '../core/state.js';
import { usePhone } from '../core/viewport.js';
import { TabNav } from '../ui/tabnav.js';

export const GROUPS = [
  { id: 'machines', icon: 'server', rail: 'top', get label() { return t('settings.page.machines'); }, tabs: [['machines', () => t('settings.page.machines')]] },
  { id: 'terminals', icon: 'terminal', rail: 'top', get label() { return t('terminals.page.terminaux'); }, tabs: [['terminals', () => t('terminals.page.terminaux')]] },
  { id: 'files', icon: 'folder', rail: 'top', get label() { return t('files.title'); }, tabs: [['files', () => t('files.title')]] },
  { id: 'local', icon: 'chip', rail: 'mid', get label() { return t('local.page.bibliotheque'); }, tabs: [['local', () => t('local.page.bibliotheque')]] },
  { id: 'agents', icon: 'agent', rail: 'mid', get label() { return t('agents.title'); }, tabs: [['agents', () => t('agents.title')]] },
  { id: 'connections', icon: 'plug', rail: 'mid', get label() { return t('agents.links.title'); }, tabs: [['connections', () => t('agents.links.title')]] },
  { id: 'activity', icon: 'chart', rail: 'end', get label() { return t('quotas.title'); }, tabs: [
    ['quotas', () => t('quotas.title')],
    ['cloud', () => t('app.routes.cloud')],
  ] },
];

export const groupOf = section => GROUPS.find(g => g.tabs.some(([id]) => id === section));

export function SectionTabs() {
  const { section, sub } = useStore(app, s => ({ section: s.route.section, sub: s.route.sub }));
  const phone = usePhone();
  const group = groupOf(section);
  const tabs = group ? group.tabs.filter(([, label]) => label) : [];
  if (tabs.length < 2) return null;
  const exact = section + (sub ? '/' + sub : '');
  const here = tabs.some(([id]) => id === exact) ? exact : section;
  return html`<${TabNav} id=${group.id} label=${group.label} phoneChips=${phone}
    tabs=${tabs.map(([id, label]) => ({ href: '#/' + id, label: label(), current: id === here }))} />`;
}

export function GroupPage({ title, lead, children }) {
  return html`<div class="view page"><div class="page-in">
    <${SectionTabs} />
    <div class="page-head"><div><h1>${title}</h1>${lead && html`<p>${lead}</p>`}</div></div>
    <div class="set-body">${children}</div>
  </div></div>`;
}
