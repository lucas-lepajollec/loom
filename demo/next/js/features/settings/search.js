import { html, useState, useEffect } from '../../core/lib.js';
import { ListPick } from '../../ui/listpick.js';
import { t } from '../../core/i18n.js';
import { get, post } from '../../core/api.js';
import { Group, Line } from './kit.js';
import { Icon } from '../../ui/icons.js';

export function SearchSettings() {
  const [loading, setLoading] = useState(true);
  const [saved, setSaved] = useState(null), [v, setV] = useState({ provider: 'duckduckgo', url: '', engines: '' });
  const [key, setKey] = useState(''), [remove, setRemove] = useState(false), [busy, setBusy] = useState(false);
  const [query, setQuery] = useState(''), [result, setResult] = useState(null), [error, setError] = useState('');
  useEffect(() => { let alive = true; get('/api/internet/search').then(r => {
    if (!alive) return; if (!r.ok) { setError(r.error); return; }
    setSaved(r); setV({ provider: r.provider, url: r.url || '', engines: r.engines || '' });
  }).catch(e => { if (alive) setError(e.message); }).finally(() => { if (alive) setLoading(false); }); return () => { alive = false; }; }, []);
  const dirty = !saved || v.provider !== saved.provider || v.url !== (saved.url || '') || v.engines !== (saved.engines || '') || !!key || remove;
  const save = async () => {
    setBusy(true); setError('');
    try {
      const body = { ...v }; if (key || remove) body.key = remove ? '' : key;
      const r = await post('/api/internet/search', body); if (!r.ok) { setError(r.error); return; }
      setSaved(r); setV({ provider: r.provider, url: r.url || '', engines: r.engines || '' }); setKey(''); setRemove(false); setResult(null);
    } finally { setBusy(false); }
  };
  const test = async () => {
    setBusy(true); setError(''); setResult(null);
    try { const r = await post('/api/internet/search/test', { query }); if (!r.ok) { setError(r.error); return; } setResult(r.results || []); }
    finally { setBusy(false); }
  };
  return html`<${Group} title=${t('search.provider')}>
    <${Line} label=${t('search.provider')} tip=${t('search.provider_tip')}>
      <${ListPick} disabled=${busy || loading} value=${v.provider} label=${t('search.provider')}
        options=${[{ value: 'duckduckgo', label: 'DuckDuckGo' }, { value: 'searxng', label: 'SearXNG' }, { value: 'brave', label: 'Brave Search' }, { value: 'tavily', label: 'Tavily' }]}
        onChange=${provider => { setV({ provider, url: '', engines: '' }); setKey(''); setRemove(false); setResult(null); }} />
    </${Line}>
    ${v.provider === 'searxng' && html`<${Line} label=${t('search.url')} tip=${t('search.searx_tip')}><input class="input sm" value=${v.url} placeholder="http://searxng:8080" onInput=${e => setV({ ...v, url: e.target.value })} /></${Line}>`}
    ${v.provider === 'searxng' && html`<${Line} label=${t('search.engines')} tip=${t('search.engines_tip')}><input class="input sm" aria-label=${t('search.engines')} value=${v.engines} placeholder=${t('settings.page.facultative')} onInput=${e => setV({ ...v, engines: e.target.value })} /></${Line}>`}
    ${v.provider !== 'duckduckgo' && html`<${Line} label=${t('search.key')} tip=${t('search.key_tip')}>
      <input class="input sm" type="password" autocomplete="off" value=${key} placeholder=${v.provider === 'searxng' ? t('settings.page.facultative') : t('search.key')} onInput=${e => { setKey(e.target.value); setRemove(false); }} />
      ${saved?.provider === v.provider && saved.key_set && !remove && html`<span class="muted">${t('search.key_stored')}</span><button class="btn sm" onClick=${() => { setRemove(true); setKey(''); }}>${t('settings.page.retirer')}</button>`}
    </${Line}>`}
    <${Line} label=${t('search.save')}><button class="btn sm" disabled=${busy || loading || !dirty} onClick=${save}>${t('search.save')}</button></${Line}>
    <${Line} label=${t('search.test')} tip=${t('search.test_tip')}><input class="input sm" aria-label=${t('search.query')} value=${query} placeholder=${t('search.query')} onInput=${e => setQuery(e.target.value)} /><button class="btn sm" disabled=${busy || dirty || !query.trim()} onClick=${test}>${busy ? html`<span class="spinner"></span>` : html`<${Icon} n="search" />`}${t('search.test')}</button></${Line}>
    ${error && html`<p class="note err" role="alert">${error}</p>`}
    ${result && html`<p class="note" role="status">${t('search.results', { n: result.length })}</p>${result.map(r => html`<p class="note"><a href=${r.URL || r.url} target="_blank" rel="noopener noreferrer">${r.Title || r.title || r.URL || r.url}</a></p>`)}`}
  </${Group}>`;
}
