import { html, useState } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { post } from '../../core/api.js';
import { Viewport } from './viewport.js';
import { Icon } from '../../ui/icons.js';
import { appPath } from './navigation.js';

export function WebView({ item, grant }) {
  const initial = appPath(item.path || '/') || '/';
  const [history, setHistory] = useState([initial]), [index, setIndex] = useState(0);
  const [input, setInput] = useState(initial), [src, setSrc] = useState(grant.url), [revision, setRevision] = useState(0);
  const [error, setError] = useState('');
  function visit(path, i) {
    if (!appPath(path)) { setError(t('preview.bad_path')); return; }
    setInput(path); setError(''); setIndex(i);
    setSrc(grant.preview.origin + path); setRevision(r => r + 1);
  }
  async function external() {
    const tab = window.open('about:blank', '_blank');
    if (!tab) { setError(t('previews.popup_blocked')); return; }
    tab.opener = null;
    const r = await post('/api/previews', { action: 'ticket', id: grant.preview.id, path: history[index], consent: true });
    if (r.ok) tab.location.replace(r.url);
    else { tab.close(); setError(r.error); }
  }
  const bar = html`
    <button type="button" class="icon-btn" aria-label=${t('preview.back')} title=${t('preview.back')} disabled=${!index} onClick=${() => visit(history[index - 1], index - 1)}><${Icon} n="left" /></button>
    <button type="button" class="icon-btn" aria-label=${t('preview.forward')} title=${t('preview.forward')} disabled=${index + 1 >= history.length} onClick=${() => visit(history[index + 1], index + 1)}><${Icon} n="right" /></button>
    <button type="button" class="icon-btn" aria-label=${t('common.refresh')} title=${t('common.refresh')} onClick=${() => visit(history[index], index)}><${Icon} n="refresh" /></button>
    <form class="up-address" onSubmit=${e => {
      e.preventDefault();
      const path = appPath(e.currentTarget.elements.namedItem('path').value);
      if (!path) { setError(t('preview.bad_path')); return; }
      setHistory([...history.slice(0, index + 1), path]); visit(path, index + 1);
    }}>
      <span class="up-address-host mono">:${item.port}</span>
      <input name="path" class="mono" aria-label=${t('preview.path')} value=${input} onInput=${e => setInput(e.currentTarget.value)} spellcheck="false" autocomplete="off" />
      <button type="submit" class="sr-only">${t('preview.go')}</button>
    </form>
    <button type="button" class="icon-btn" aria-label=${t('preview.external')} title=${t('preview.external')} onClick=${external}><${Icon} n="external" /></button>`;
  return html`${error && html`<p class="up-status" role="alert">${error}</p>`}
    <${Viewport} bar=${bar}><iframe key=${revision} title=${item.label || ':' + item.port} src=${src} referrerpolicy="no-referrer"
      sandbox="allow-scripts allow-same-origin allow-forms allow-downloads allow-modals allow-pointer-lock" /></${Viewport}>`;
}
