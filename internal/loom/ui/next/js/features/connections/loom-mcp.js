// Serveur MCP Loom (/mcp/loom) : point d'accès Streamable HTTP léger pour
// permettre à n'importe quel agent (T3 Code, Claude, Codex, Hermes…) de copier/
// synchroniser des serveurs MCP dans Loom et d'observer le homelab.
import { html, useState, useEffect, cls } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { get, post } from '../../core/api.js';
import { Icon } from '../../ui/icons.js';
import { confirm, toast } from '../../ui/dialog.js';
import { copyText } from '../../ui/clipboard.js';

export function LoomMCPServerCard() {
  const [data, setData] = useState(null);
  const [token, setToken] = useState('');
  const [busy, setBusy] = useState(false);

  const load = () => get('/api/mcp/server').then(setData).catch(() => setData(null));
  useEffect(() => { load(); }, []);

  const rotate = async () => {
    setBusy(true);
    const r = await post('/api/mcp/server', { action: 'rotate' }).catch(e => ({ ok: false, error: e.message }));
    setBusy(false);
    if (!r.ok) return toast(r.error || t('common.error'), 'err');
    setData(r);
    setToken(r.token || '');
    toast(t('v2.mcp_srv.rotated'));
  };

  const revoke = async () => {
    if (!await confirm(t('v2.mcp_srv.revoke_title'), t('v2.mcp_srv.revoke_body'), { ok: t('v2.mcp_srv.revoke'), danger: true })) return;
    setBusy(true);
    const r = await post('/api/mcp/server', { action: 'revoke' }).catch(e => ({ ok: false, error: e.message }));
    setBusy(false);
    if (!r.ok) return toast(r.error || t('common.error'), 'err');
    setData(r);
    setToken('');
    toast(t('v2.mcp_srv.revoked'));
  };

  if (!data) return null;
  const endpoint = data.url || (location.origin + '/mcp/loom');
  const snippet = JSON.stringify({
    mcpServers: {
      loom: {
        type: 'http',
        url: endpoint,
        headers: { Authorization: 'Bearer ' + (token || '<LOOM_MCP_TOKEN>') },
      },
    },
  }, null, 2);

  return html`<section class="card pad" style="margin-bottom:14px">
    <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;margin-bottom:6px">
      <${Icon} n="server" />
      <h2 style="margin:0;font-size:15px">${t('v2.mcp_srv.title')}</h2>
      <span class=${cls('tag', data.configured ? 'green' : '')}>${data.configured ? t('v2.mcp_srv.active') : t('v2.mcp_srv.no_token')}</span>
      ${data.last_client && html`<span class="tag blue mono">${data.last_client}</span>`}
      <span class="grow"></span>
      <div class="chips">
        <button type="button" class="btn sm primary" disabled=${busy} onClick=${rotate}>
          <${Icon} n="key" />${data.configured ? t('v2.mcp_srv.rotate') : t('v2.mcp_srv.generate')}
        </button>
        ${data.configured && html`<button type="button" class="btn sm" disabled=${busy} onClick=${revoke}>${t('v2.mcp_srv.revoke')}</button>`}
      </div>
    </div>
    <p class="muted" style="margin:0 0 8px;font-size:12.5px">${t('v2.mcp_srv.desc')}</p>
    <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap">
      <code class="mono" style="font-size:12px">${endpoint}</code>
      <button type="button" class="btn sm" onClick=${async () => toast(await copyText(endpoint) ? t('v2.common.copied') : t('v2.common.copy_denied'))}>${t('v2.common.copy')}</button>
      <button type="button" class="btn sm" onClick=${async () => toast(await copyText(snippet) ? t('v2.common.copied') : t('v2.common.copy_denied'))}>${t('v2.mcp_srv.copy_cfg')}</button>
    </div>
    ${token && html`<div class="card pad-sm" style="margin-top:10px;background:var(--bg-2)">
      <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;margin-bottom:4px">
        <span class="muted" style="font-size:12px">${t('v2.mcp_srv.token_once')}</span>
        <button type="button" class="btn sm" onClick=${async () => toast(await copyText(token) ? t('v2.common.copied') : t('v2.common.copy_denied'))}>${t('v2.common.copy')}</button>
      </div>
      <code class="mono" style="word-break:break-all;font-size:12px">${token}</code>
    </div>`}
  </section>`;
}
