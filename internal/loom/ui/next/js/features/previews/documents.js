import { html, useEffect, useState } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { post } from '../../core/api.js';
import { md } from '../../ui/md.js';
import { Viewport } from './viewport.js';
import { renderedMarkdown } from './artifacts.js';

export function HTMLFrame({ content, title }) {
  const [state, setState] = useState({ url: '', error: '' });
  useEffect(() => {
    let current = true;
    setState({ url: '', error: '' });
    post('/api/previews/document', { html: content }).then(result => {
      if (!current) return;
      const valid = result.ok && /^\/api\/previews\/document\?id=[a-z0-9]+$/i.test(result.url || '');
      setState({ url: valid ? result.url : '', error: valid ? '' : (result.error || t('preview.document_unavailable')) });
    });
    return () => { current = false; };
  }, [content]);
  if (state.error) return html`<p role="alert" class="up-status">${state.error}</p>`;
  if (!state.url) return html`<p role="status" class="up-status">${t('connections.mcp.loading')}</p>`;
  return html`<${Viewport}><iframe title=${title} sandbox="allow-scripts" referrerpolicy="no-referrer" src=${state.url} /></${Viewport}>`;
}

export function PreviewMode({ source, setSource }) {
  return html`<div class="cm-preview-mode" role="group" aria-label=${t('agents.insp.preview')}>
    <button type="button" class=${!source && 'on'} aria-pressed=${!source} onClick=${() => setSource(false)}>${t('agents.preview.rendered')}</button>
    <button type="button" class=${source && 'on'} aria-pressed=${source} onClick=${() => setSource(true)}>${t('agents.preview.raw')}</button>
  </div>`;
}

function SVGDocument({ item }) {
  const [url, setURL] = useState('');
  useEffect(() => {
    const src = URL.createObjectURL(new Blob([item.content], { type: 'image/svg+xml' }));
    setURL(src);
    return () => URL.revokeObjectURL(src);
  }, [item.content]);
  return html`<div class="up-image checked">${url && html`<img alt=${item.label} src=${url} />`}</div>`;
}

export function DocumentView({ item }) {
  const [source, setSource] = useState(false);
  if (typeof item.content !== 'string') return html`<p role="status" class="up-status">${t('preview.document_unavailable')}</p>`;
  return html`<${PreviewMode} source=${source} setSource=${setSource} />
    ${source ? html`<pre class="cm-preview-code">${item.content}</pre>`
      : item.format === 'html' ? html`<${HTMLFrame} title=${item.label} content=${item.content} />`
      : item.format === 'svg' ? html`<${SVGDocument} item=${item} />`
      : html`<article class="md cm-preview-md" dangerouslySetInnerHTML=${{ __html: md(renderedMarkdown(item.content)) }}></article>`}`;
}

export function ReaderView({ item }) {
  const [state, setState] = useState({ busy: false, error: '', content: '' });
  useEffect(() => {
    let active = true;
    setState({ busy: true, error: '', content: '' });
    post('/api/previews/reader', { url: item.path }, { timeout: 16000 }).then(result => {
      if (active) setState({ busy: false, error: result.ok ? '' : t('preview.reader_unavailable'), content: result.ok ? result.content : '' });
    });
    return () => { active = false; };
  }, [item.path]);
  return html`<div class="up-reader">
    <small class="mono">${item.path}</small>
    <div class="up-toolbar"><a class="btn sm" href=${item.path} target="_blank" rel="noopener noreferrer">${t('preview.external')}</a></div>
    ${state.busy && html`<p role="status">${t('connections.mcp.loading')}</p>`}
    ${state.error && html`<p role="alert">${state.error}</p>`}
    ${state.content && html`<article class="md cm-preview-md" dangerouslySetInnerHTML=${{ __html: md(state.content) }}></article>`}
  </div>`;
}
