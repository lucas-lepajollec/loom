import { html, useStore } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { app, go } from '../../core/state.js';
import { Modal } from '../../ui/dialog.js';
import { Icon, LoomMark } from '../../ui/icons.js';

const SEEN_KEY = 'loom-v2-welcome-seen';

export function openWelcome() { app.set({ welcome: true }); }
export function initWelcome() {
  try {
    if (!localStorage.getItem(SEEN_KEY)) {
      localStorage.setItem(SEEN_KEY, '1');
    }
  } catch (_) {}
}

export function Welcome() {
  const open = useStore(app, s => s.welcome);
  if (!open) return null;
  const close = () => { try { localStorage.setItem(SEEN_KEY, '1'); } catch (_) {} app.set({ welcome: false }); };
  const jump = sec => { close(); go(sec); };
  return html`<${Modal} title="Loom" sub=${t('v2.welcome.sub')} onClose=${close}
      foot=${html`<button type="button" class="btn primary" onClick=${close}>${t('ui.dialog.fermer')}</button>`}>
    <div class="welcome-v2">
      <div style="display:flex;align-items:center;gap:12px;margin-bottom:14px">
        <${LoomMark} size=${32} />
        <div>
          <b>Loom v2</b>
          <div class="muted" style="font-size:13px">${t('v2.welcome.desc')}</div>
        </div>
      </div>
      <div class="chips" style="gap:8px;flex-wrap:wrap">
        <button type="button" class="btn sm" onClick=${() => jump('machines')}><${Icon} n="server" />${t('v2.welcome.machines')}</button>
        <button type="button" class="btn sm" onClick=${() => jump('terminals')}><${Icon} n="terminal" />${t('v2.welcome.terminals')}</button>
        <button type="button" class="btn sm" onClick=${() => jump('local')}><${Icon} n="chip" />${t('v2.welcome.local')}</button>
        <button type="button" class="btn sm" onClick=${() => jump('agents')}><${Icon} n="agent" />${t('v2.welcome.agents')}</button>
        <button type="button" class="btn sm" onClick=${() => jump('quotas')}><${Icon} n="chart" />${t('v2.welcome.quotas')}</button>
        <button type="button" class="btn sm" onClick=${() => jump('connections')}><${Icon} n="plug" />${t('v2.welcome.connections')}</button>
      </div>
    </div>
  </${Modal}>`;
}
