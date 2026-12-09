// Jauges de la machine d'inférence : mémoire vidéo et mémoire vive.
import { html, useEffect, useState, useStore } from '../../core/lib.js';
import { getLang, t } from '../../core/i18n.js';
import { get } from '../../core/api.js';
import { app } from '../../core/state.js';
import { visibleRefresh } from '../../core/poll.js';

const gib = mb => new Intl.NumberFormat(getLang(), { minimumFractionDigits: 1, maximumFractionDigits: 1 }).format(mb / 1024);

// Mémoire vidéo et mémoire vive de la machine d'inférence.
export function useHardware() {
  const gpus = useStore(app, s => s.gpus);
  const [ram, setRam] = useState(null);
  useEffect(() => visibleRefresh(async alive => {
    const result = await get('/api/ram', { timeout: 6000 }).catch(() => null);
    if (alive()) setRam(result?.total > 0 ? result : null);
  }, 5000), []);
  const gpu = (gpus || [])[0];
  return { gpu: gpu?.total > 0 && Number.isFinite(gpu.used) ? gpu : null, ram };
}

function Meter({ label, used, total, detail }) {
  const percent = Math.min(100, Math.max(0, Math.round(used * 100 / total)));
  return html`<div class="engine-meter">
    <div><span>${label}</span><span class="num">${gib(used)} / ${gib(total)} ${t('local.page.go')}</span></div>
    <div class="gauge" role="meter" aria-label=${label} aria-valuemin="0" aria-valuemax="100" aria-valuenow=${percent} title=${detail || ''}><i style=${{ width: percent + '%' }}></i></div>
  </div>`;
}

export function HardwareMeters() {
  const { gpu, ram } = useHardware();
  if (!gpu && !ram) return null;
  return html`<div class="engine-meters">
    ${gpu && html`<${Meter} label=${t('engines.vram')} used=${gpu.used} total=${gpu.total} detail=${gpu.name} />`}
    ${ram && html`<${Meter} label=${t('engines.ram')} used=${ram.used} total=${ram.total} />`}
  </div>`;
}

