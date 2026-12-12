// Agents (Observateur multi-machines via Loom Nodes + lancement rapide en terminal backup).
import { html, useState, useEffect, cls } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { get } from '../../core/api.js';
import { Icon } from '../../ui/icons.js';
import { toast } from '../../ui/dialog.js';
import { usePhone } from '../../core/viewport.js';
import { PhoneHeader } from '../../app/phone-nav.js';
import { openTerminalWith } from '../terminals/page.js';

function AgentMachineCard({ m }) {
  const installed = (m.agents || []).filter(a => a.installed);
  const missing = (m.agents || []).filter(a => !a.installed);

  const launch = a => openTerminalWith({
    target: m.machine_id,
    command: a.launch_command || a.binary,
    title: `${a.name} · ${m.machine_name || m.hostname}`,
  });

  const updateCLI = a => openTerminalWith({
    target: m.machine_id,
    command: a.update_command,
    title: `${t('v2.common.update')} ${a.name} · ${m.machine_name || m.hostname}`,
  });

  return html`<section class="card pad" style="margin-bottom:14px">
    <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;margin-bottom:10px">
      <i class=${cls('dot', m.online ? 'green' : 'red')}></i>
      <h2 style="margin:0;font-size:15px">${m.machine_name || m.hostname}</h2>
      <span class="muted mono" style="font-size:12px">${m.hostname}</span>
      <span class="grow"></span>
      ${m.online && m.can_launch && html`<button type="button" class="btn sm primary" onClick=${() => openTerminalWith({ target: m.machine_id, command: 'claude', title: 'Claude · ' + (m.machine_name || m.hostname) })}>
        <${Icon} n="terminal" />${t('v2.agents.launch_claude')}
      </button>`}
    </div>

    ${m.error && html`<p class="muted" style="margin:0 0 8px">${t('v2.common.node_offline', { error: m.error })}</p>`}

    ${installed.length > 0 ? html`<div style="display:flex;flex-direction:column;gap:4px">
      ${installed.map(a => html`<div key=${a.id} class="set-line" style="padding:8px 0;border-top:1px solid var(--border)">
        <div class="set-l" style="min-width:0">
          <b>${a.name}</b>
          <span class="mono muted">${a.version ? 'v' + a.version : a.binary}</span>
          ${a.up_to_date === true && html`<span class="tag green">${t('v2.common.up_to_date')}</span>`}
          ${a.up_to_date === false && html`<span class="tag amber">${t('v2.common.update_avail', { version: a.latest })}</span>`}
        </div>
        <div class="set-c">
          ${a.up_to_date === false && a.update_command && m.can_launch && html`<button type="button" class="btn sm" onClick=${() => updateCLI(a)}><${Icon} n="refresh" />${t('v2.common.update')}</button>`}
          ${a.launch_command && m.can_launch && html`<button type="button" class="btn sm" onClick=${() => launch(a)}><${Icon} n="terminal" />${t('v2.common.terminal')}</button>`}
        </div>
      </div>`)}
    </div>` : !m.error && html`<p class="muted" style="margin:6px 0 0;font-size:13px">${t('v2.agents.none')}</p>`}

    ${missing.length > 0 && !m.error && html`<div class="muted" style="font-size:12px;margin-top:10px">
      ${t('v2.agents.missing', { list: missing.map(a => a.name).join(', ') })}
    </div>`}
  </section>`;
}

export function AgentsPage() {
  const phone = usePhone();
  const [data, setData] = useState(null);
  const [busy, setBusy] = useState(false);

  const load = async () => {
    setBusy(true);
    try {
      const r = await get('/api/agents/inventory', { timeout: 12000 });
      if (r.ok) setData(r);
    } catch (e) {
      toast(e.message || t('v2.agents.probe_err'), 'err');
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => { load(); }, []);

  const refreshBtn = phone
    ? html`<button type="button" class="icon-btn" disabled=${busy} aria-label=${t('v2.common.refresh')} title=${t('v2.common.refresh')} onClick=${load}><${Icon} n="refresh" /></button>`
    : html`<button type="button" class="btn sm" disabled=${busy} onClick=${load}><${Icon} n="refresh" />${busy ? t('v2.common.probing') : t('v2.common.refresh')}</button>`;

  return html`<div class="view page">
    ${phone && html`<${PhoneHeader} title=${t('v2.agents.title')} actions=${refreshBtn} />`}
    <div class="page-in">
      ${!phone && html`<div class="page-head">
        <div>
          <h1>${t('v2.agents.title')}</h1>
          <p>${t('v2.agents.lead')}</p>
        </div>
        <div class="chips">
          <a class="btn sm" href="#/quotas"><${Icon} n="chart" />${t('v2.agents.view_quotas')}</a>
          ${refreshBtn}
        </div>
      </div>`}
      ${!data && html`<div class="skeleton" style="height:180px"></div>`}
      ${(data?.machines || []).map(m => html`<${AgentMachineCard} key=${m.machine_id} m=${m} />`)}
    </div>
  </div>`;
}
