// Synchronisation bidirectionnelle des serveurs MCP entre Loom (mcp.json) et T3 Code (~/.t3/userdata/settings.json).
import { html, useState, useEffect, cls } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { get, post } from '../../core/api.js';
import { Icon } from '../../ui/icons.js';
import { toast } from '../../ui/dialog.js';

const STATUS_META = {
  in_sync: ['v2.t3.status_in_sync', 'green'],
  loom_only: ['v2.t3.status_loom_only', 'blue'],
  t3_only: ['v2.t3.status_t3_only', 'amber'],
  diff: ['v2.t3.status_diff', 'amber'],
};

export function T3MCPSyncCard({ onSynced }) {
  const [data, setData] = useState(null);
  const [busy, setBusy] = useState(false);

  const load = () => get('/api/mcp/t3').then(setData).catch(() => setData(null));
  useEffect(() => { load(); }, []);

  const sync = async (direction, names = []) => {
    setBusy(true);
    const r = await post('/api/mcp/t3/sync', { direction, names }).catch(e => ({ ok: false, error: e.message }));
    setBusy(false);
    if (!r.ok) return toast(r.error || t('v2.t3.sync_err'), 'err');
    setData(r);
    const imp = (r.imported || []).length;
    const exp = (r.exported || []).length;
    toast(t('v2.t3.synced', { imp, exp }));
    onSynced?.();
  };

  if (!data) return null;
  const items = data.items || [];
  const t3Only = items.filter(i => i.status === 't3_only').length;
  const loomOnly = items.filter(i => i.status === 'loom_only').length;
  const diffs = items.filter(i => i.status === 'diff').length;
  const synced = items.length - t3Only - loomOnly - diffs;

  return html`<section class="card pad" style="margin-bottom:16px">
    <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;margin-bottom:8px">
      <${Icon} n="plug" />
      <h2 style="margin:0;font-size:15px">${t('v2.t3.title')}</h2>
      <span class=${cls('tag', data.detected ? 'green' : '')}>${data.detected ? t('v2.t3.detected') : t('v2.t3.not_detected')}</span>
      <span class="grow"></span>
      ${data.detected && html`<div class="chips">
        <button type="button" class="btn sm" disabled=${busy} onClick=${() => sync('import')}>${t('v2.t3.import')}</button>
        <button type="button" class="btn sm" disabled=${busy} onClick=${() => sync('export')}>${t('v2.t3.export')}</button>
        <button type="button" class="btn sm primary" disabled=${busy} onClick=${() => sync('both')}>${t('v2.t3.merge')}</button>
      </div>`}
    </div>
    <div class="muted mono" style="font-size:12px;margin-bottom:8px">${data.path || '~/.t3/userdata/settings.json'}</div>
    ${data.detected && html`
      <div class="muted" style="font-size:12px;margin-bottom:8px">
        ${t('v2.t3.summary', { total: items.length, synced })}
        ${t3Only > 0 ? t('v2.t3.only_t3', { n: t3Only }) : ''}
        ${loomOnly > 0 ? t('v2.t3.only_loom', { n: loomOnly }) : ''}
        ${diffs > 0 ? t('v2.t3.diffs', { n: diffs }) : ''}
      </div>
      <div style="display:flex;flex-direction:column;gap:4px">
        ${items.map(it => {
          const [key, tone] = STATUS_META[it.status] || ['', ''];
          const label = key ? t(key) : it.status;
          return html`<div key=${it.name} class="set-line" style="padding:6px 0;border-top:1px solid var(--border)">
            <div class="set-l">
              <b class="mono">${it.name}</b>
              ${it.transport && html`<span class="tag">${it.transport}</span>`}
              <span class=${cls('tag', tone)}>${label}</span>
            </div>
            <div class="set-c">
              ${(it.status === 't3_only' || it.status === 'diff') && html`<button type="button" class="btn sm" disabled=${busy} onClick=${() => sync('import', [it.name])}>← Loom</button>`}
              ${(it.status === 'loom_only' || it.status === 'diff') && html`<button type="button" class="btn sm" disabled=${busy} onClick=${() => sync('export', [it.name])}>→ T3</button>`}
            </div>
          </div>`;
        })}
      </div>
    `}
  </section>`;
}
