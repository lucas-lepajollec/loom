import { html } from '../core/lib.js';
import { t } from '../core/i18n.js';
import { Icon } from '../ui/icons.js';
import { phoneBack, refreshEngineNode, refreshStatus } from '../core/state.js';
import { VoiceMode } from '../features/voice/mode.js';
import { usePullRefresh } from './touch.js';
import { BurgerButton } from './phone-nav.js';

function MoreList() {
  const pull = usePullRefresh(() => Promise.allSettled([refreshStatus(), refreshEngineNode()]));
  const links = [
    ['engines', 'server', t('engines.title')],
    ['local', 'chip', t('chat.picker.local')],
    ['cloud', 'cloud', t('app.routes.cloud')],
    ['quotas', 'chart', t('app.groups.activity')],
    ['agents', 'agent', t('agents.title')],
    ['machines', 'server', t('settings.page.machines')],
    ['files', 'folder', t('files.title'), t('files.second_brain')],
    ['connections', 'plug', t('agents.links.title'), t('connections.more_sub')],
    ['settings', 'gear', t('app.palette.reglages')],
    ['more/jarvis', 'waveform', t('mobile.talk_jarvis')],
  ];
  return html`<div class="view phone-page">
    <header class="phone-title"><${BurgerButton} /><h1>${t('mobile.more')}</h1></header>
    <div class="phone-scroll more-list" ...${pull}>
      <nav class="more-links" aria-label=${t('mobile.more')}>
        ${links.map(([id, icon, label, sub]) => html`<a class="phone-link" href=${'#/' + id} key=${id}><${Icon} n=${icon} /><span><b>${label}</b>${sub && html`<small>${sub}</small>`}</span><${Icon} n="right" /></a>`)}
      </nav>
    </div>
  </div>`;
}

export function MorePage({ route }) {
  return route.sub === 'jarvis'
    ? html`<div class="view chat-view"><${VoiceMode} onClose=${(_inject, destination) => { if (!destination) phoneBack(); }} /></div>`
    : html`<${MoreList} />`;
}
