// Vision des connexions SSH entre machines (métadonnées publiques uniquement :
// alias ~/.ssh/config, noms/empreintes de clés publiques, correspondance authorized_keys).
import { html, useState, useEffect, cls } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { get } from '../../core/api.js';
import { Icon } from '../../ui/icons.js';
import { openTerminalWith } from '../terminals/page.js';

export function SSHTopology() {
  const [data, setData] = useState(null);
  const [busy, setBusy] = useState(false);

  const load = async () => {
    setBusy(true);
    try {
      const r = await get('/api/machines/ssh', { timeout: 10000 });
      if (r?.ok) setData(r.machines || []);
    } catch (_) {
      setData(old => old || []);
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => { load(); }, []);

  return html`<section class="machine-section" style="margin-top:18px">
    <div style="display:flex;align-items:center;gap:10px;margin-bottom:8px">
      <h2 style="margin:0">${t('v2.ssh.title')}</h2>
      <span class="grow"></span>
      <button type="button" class="btn sm" disabled=${busy} onClick=${load}><${Icon} n="refresh" />${busy ? t('v2.common.probing') : t('v2.common.refresh')}</button>
    </div>
    ${data === null && html`<div class="skeleton" style="height:100px"></div>`}
    ${data && data.map(m => html`<div key=${m.machine_id} class="card pad" style="margin-bottom:10px">
      <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;margin-bottom:8px">
        <i class=${cls('dot', m.online ? 'green' : 'red')}></i>
        <b>${m.machine_name || m.hostname}</b>
        ${m.host_ip && html`<span class="mono muted" style="font-size:12px">${m.host_ip}</span>`}
        <span class="grow"></span>
        <span class="tag">${t('v2.ssh.pub_keys', { n: (m.public_keys || []).length })}</span>
        <span class="tag">${t('v2.ssh.auth_keys', { n: (m.authorized_keys || []).length })}</span>
      </div>
      ${m.error && html`<div class="muted" style="font-size:12px">${t('v2.common.node_offline', { error: m.error })}</div>`}
      ${(m.outbound || []).length > 0 ? html`<div style="display:flex;flex-direction:column;gap:4px">
        ${m.outbound.map((e, i) => html`<div key=${e.alias + i} class="set-line" style="padding:6px 0;border-top:1px solid var(--border)">
          <div class="set-l" style="min-width:0;flex-wrap:wrap">
            <span class="mono"><b>${e.alias}</b></span>
            <span class="muted">→</span>
            <span class="mono">${e.user ? e.user + '@' : ''}${e.hostname || e.alias}${e.port && e.port !== '22' ? ':' + e.port : ''}</span>
            ${e.target_machine_name && html`<span class="tag blue">${e.target_machine_name}</span>`}
            ${e.identity_key && html`<span class="tag mono">${e.identity_key}</span>`}
            ${e.key_verified && html`<span class="tag green">${t('v2.ssh.key_verified')}</span>`}
          </div>
          <div class="set-c">
            ${m.online && html`<button type="button" class="btn sm" onClick=${() => openTerminalWith({
              target: m.machine_id,
              command: 'ssh ' + e.alias,
              title: `SSH ${e.alias}`,
            })}><${Icon} n="terminal" />SSH</button>`}
          </div>
        </div>`)}
      </div>` : !m.error && html`<div class="muted" style="font-size:12px">${t('v2.ssh.empty')}</div>`}
    </div>`)}
  </section>`;
}
