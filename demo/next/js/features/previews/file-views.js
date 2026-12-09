import { html, useState, useEffect, useMemo, useRef } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { request, get } from '../../core/api.js';
import { api } from '../agents/client.js';
import { resolvePreviewFileLink } from '../agents/panel-helpers.js';
import { md } from '../chat/md.js';
import { HTMLFrame, PreviewMode } from './documents.js';
import { renderedMarkdown } from './artifacts.js';
import { fileQuery, useAgentFiles } from './navigation.js';

async function readAttachment(url) {
  const response = await request(url);
  if (!response.ok) throw Object.assign(new Error('HTTP ' + response.status), { status: response.status });
  const limit = 2 * 1024 * 1024;
  if (Number(response.headers.get('Content-Length')) > limit) {
    response.body?.cancel();
    return { too_large: true };
  }
  // Codeman streams the checked attachment with its size. Reading a bounded
  // prefix also handles older versions that omit Content-Length.
  const reader = response.body.getReader(), decoder = new TextDecoder();
  let content = '', size = 0;
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) return { content: content + decoder.decode() };
      size += value.length;
      if (size > limit) return { too_large: true };
      content += decoder.decode(value, { stream: true });
    }
  } finally { await reader.cancel(); }
}

export function TextView({ item, renderer, session, select, onUnavailable, fileURL }) {
  const [source, setSource] = useState(false), [data, setData] = useState(null), [error, setError] = useState('');
  useEffect(() => {
    let active = true;
    const read = item.attachmentId ? readAttachment(fileURL(item.path)) : useAgentFiles(item, session) ? api.fileContent(session.id, item.path, '&lines=10000') : get('/api/files/read?' + fileQuery(item, session));
    read.then(data => { if (active) setData(data || {}); }).catch(e => {
      if (!active) return;
      const missing = e.code === 'NOT_FOUND' || e.status === 404 || /not found|no such file/i.test(e.message);
      if (missing) onUnavailable?.();
      setError(missing ? t('preview.file_missing') : e.message);
    });
    return () => { active = false; };
  }, [item.path, item.target, item.attachmentId, session.id]);
  const text = data?.content, markdown = renderer.id === 'markdown';
  const rendered = useMemo(() => markdown && !source && typeof text === 'string' ? md(renderedMarkdown(text)) : '', [markdown, source, text]);
  if (error) return html`<div class="up-status" role="alert"><p>${error}</p><small class="mono">${item.path}</small></div>`;
  if (!data) return html`<p role="status">${t('connections.mcp.loading')}</p>`;
  if (typeof text !== 'string') return html`<p>${t(data.too_large ? 'agents.files.truncated' : 'agents.files.binary')}</p>`;
  return html`${renderer.id !== 'code' && html`<${PreviewMode} source=${source} setSource=${setSource} />`}
    ${markdown && !source ? html`<div class="md cm-preview-md" onClick=${e => {
      const a = e.target.closest('a');
      const href = a?.dataset.fileHref;
      if (!href || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
      const path = resolvePreviewFileLink(href, session.workingDir, item.path);
      if (path) { e.preventDefault(); select({ ...item, path, label: '', attachmentId: undefined }); }
    }} dangerouslySetInnerHTML=${{ __html: rendered }}></div>`
    : renderer.id === 'html' && !source && !data.truncated ? html`<${HTMLFrame} content=${text} title=${item.path} />`
    : html`<pre class="cm-preview-code">${text}</pre>`}
    ${data.truncated && html`<p>${t('agents.files.truncated')}</p>`}`;
}

function Download({ item, url }) {
  return html`<a class="btn sm" href=${url} download=${item.path.split('/').pop()}>${t('resources.sem.download')}</a>`;
}
export function PDFView({ item, fileURL }) {
  const url = fileURL(item.path);
  return html`<iframe class="up-pdf" src=${url} title=${item.path}></iframe><${Download} item=${item} url=${url} />`;
}
export function MediaView({ item, fileURL }) {
  const tag = /\.(?:mp4|m4v|webm|mov)$/i.test(item.path) ? 'video' : 'audio';
  const [failed, setFailed] = useState(false);
  return html`<${tag} controls playsinline preload="metadata" aria-label=${item.path} src=${fileURL(item.path)} onError=${() => setFailed(true)} />
    ${failed && html`<p role="alert">${t('preview.media_error')}</p>`}<${Download} item=${item} url=${fileURL(item.path)} />`;
}
export function ImageView({ item, fileURL, session, onUnavailable }) {
  const [zoom, setZoom] = useState(0), [grid, setGrid] = useState(true);
  const [dims, setDims] = useState(null), [bytes, setBytes] = useState(null), [failed, setFailed] = useState(false);
  const url = fileURL(item.path), img = useRef();
  const [src, setSrc] = useState('');
  const currentScale = () => zoom || (dims && img.current?.clientWidth / dims[0]) || 1;
  useEffect(() => {
    const controller = new AbortController();
    if (useAgentFiles(item, session) && /\.svg$/i.test(item.path)) {
      let blobURL = '';
      request(url, { signal: controller.signal }).then(async r => {
        const size = Number(r.headers.get('Content-Length'));
        if (r.status === 404 && !controller.signal.aborted) onUnavailable?.();
        if (!r.ok || !size || size > 2 * 1024 * 1024) throw new Error('unavailable image');
        const data = await r.blob();
        if (!controller.signal.aborted && data.size <= 2 * 1024 * 1024) {
          blobURL = URL.createObjectURL(new Blob([data], { type: 'image/svg+xml' }));
          setSrc(blobURL); setBytes(data.size);
        }
      }).catch(() => { if (!controller.signal.aborted) setFailed(true); });
      return () => { controller.abort(); if (blobURL) URL.revokeObjectURL(blobURL); };
    }
    setSrc(url);
    request(url, { method: 'HEAD', signal: controller.signal }).then(r => {
      if (controller.signal.aborted) return;
      if (r.status === 404) onUnavailable?.();
      if (r.ok && r.headers.has('Content-Length')) setBytes(Number(r.headers.get('Content-Length')));
    }).catch(() => {});
    return () => controller.abort();
  }, [url, item.path, session.agent, item.explicitTarget]);
  return html`<div class="up-toolbar">
    <button class="btn sm" aria-pressed=${!zoom} onClick=${() => setZoom(0)}>${t('preview.fit')}</button>
    <button class="btn sm" onClick=${() => setZoom(1)}>100%</button>
    <button class="btn sm" aria-label=${t('preview.zoom_out')} onClick=${() => setZoom(Math.max(.0625, currentScale()/1.5))}>−</button>
    <button class="btn sm" aria-label=${t('preview.zoom_in')} onClick=${() => setZoom(Math.min(16, currentScale()*1.5))}>+</button>
    <button class="btn sm" aria-pressed=${grid} onClick=${() => setGrid(!grid)}>${t('preview.grid')}</button>
    <${Download} item=${item} url=${url} /></div>
    <div class=${'up-image' + (grid ? ' checked' : '')}>${src && html`<img ref=${img} src=${src} alt=${item.label || item.path}
      style=${zoom && dims ? { width: zoom * dims[0], maxWidth: 'none', maxHeight: 'none' } : undefined}
      onLoad=${e => setDims([e.currentTarget.naturalWidth, e.currentTarget.naturalHeight])} onError=${() => setFailed(true)} />`}</div>
    ${failed && html`<p role="alert">${t('preview.media_error')}</p>`}
    <small>${dims && dims.join(' × ') + ' px'} ${bytes !== null && ' · ' + t('preview.bytes', { n: bytes.toLocaleString() })}</small>`;
}
