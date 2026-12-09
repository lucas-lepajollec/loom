// Visionneuse plein écran de tout ce qu'une session montre : images, PDF,
// vidéos, code, Markdown, 3D, sites locaux. Flèches pour passer d'un élément
// à l'autre, Échap pour fermer, épingle pour le garder à côté du fil.
import { html, createStore, useStore, useEffect, useLayoutEffect, useRef, useState, cls } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { Icon } from '../../ui/icons.js';
import { Portal, toast } from '../../ui/dialog.js';
import { copyText } from '../../ui/clipboard.js';
import { PreviewBody, prepareItem, itemTitle } from './open.js';
import { previewFileURL } from './navigation.js';
import { previewKey } from './deck.js';
import { pins, isPinned, togglePin } from './pins.js';

export const IMAGE_FILE = /\.(?:png|jpe?g|webp|gif|avif|bmp|svg|ico)$/i;
export const viewer = createStore({ items: [], index: 0, session: {} });

// items : éléments d'aperçu ({ kind: 'file', path } ou { kind: 'port', port, path }).
export function openViewer(items, index = 0, session = {}) {
  const list = (items || []).filter(Boolean);
  if (list.length) viewer.set({ items: list, index: Math.min(Math.max(0, index), list.length - 1), session: session || {} });
}
const close = () => viewer.set({ items: [], index: 0, session: {} });

export function Viewer() {
  const { items, index, session } = useStore(viewer);
  if (!items.length) return null;
  return html`<${Portal}><${Frame} items=${items} index=${index} session=${session} /></${Portal}>`;
}

function ImageItem({ item, session }) {
  const [src, setSrc] = useState(''), [full, setFull] = useState(false), [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    setSrc(''); setFull(false); setFailed(false);
    prepareItem(item, session).then(r => { if (live) setSrc(previewFileURL(r.item, session)); }).catch(() => { if (live) setFailed(true); });
    return () => { live = false; };
  }, [previewKey(item), session.id]);
  if (failed) return html`<p class="lightbox-error">${t('preview.media_error')}</p>`;
  return html`<div class=${cls('lightbox-stage', full && 'full')}>${src && html`<img src=${src} alt=${itemTitle(item)}
    title=${full ? t('lightbox.fit') : t('lightbox.actual')} onClick=${() => setFull(!full)} onError=${() => setFailed(true)} />`}</div>`;
}

function Frame({ items, index, session }) {
  const item = items[index], many = items.length > 1;
  const pinned = useStore(pins, s => isPinned(s, session.id, item));
  const [revision, setRevision] = useState(0);
  const box = useRef(), previous = useRef(document.activeElement);
  const go = d => viewer.set({ index: (index + d + items.length) % items.length });
  const image = item.kind === 'file' && IMAGE_FILE.test(item.path);
  useLayoutEffect(() => {
    const key = e => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); }
      else if (many && e.key === 'ArrowLeft' && !e.target.closest?.('input,textarea,[contenteditable]')) { e.preventDefault(); go(-1); }
      else if (many && e.key === 'ArrowRight' && !e.target.closest?.('input,textarea,[contenteditable]')) { e.preventDefault(); go(1); }
    };
    document.addEventListener('keydown', key, true);
    return () => document.removeEventListener('keydown', key, true);
  }, [index, items]);
  useEffect(() => { box.current?.focus({ preventScroll: true }); return () => { if (previous.current?.isConnected) previous.current.focus(); }; }, []);
  const name = itemTitle(item);
  return html`<div class="lightbox viewer" ref=${box} tabIndex="-1" role="dialog" aria-modal="true" aria-label=${name}
    onClick=${e => { if (e.target === e.currentTarget || e.target.classList.contains('lightbox-stage')) close(); }}>
    <div class="lightbox-bar">
      <span class="lightbox-name trunc" title=${item.path || name}>${name}</span>
      ${many && html`<span class="lightbox-count">${index + 1} / ${items.length}</span>`}
      ${session.id && html`<button type="button" class=${cls('icon-btn', pinned && 'on')} aria-pressed=${pinned}
        aria-label=${t(pinned ? 'viewer.unpin' : 'viewer.pin')} title=${t(pinned ? 'viewer.unpin' : 'viewer.pin')}
        onClick=${() => { togglePin(session.id, item); toast(t(pinned ? 'viewer.unpinned' : 'viewer.pinned')); }}><${Icon} n="pin" /></button>`}
      ${item.kind === 'file' && html`<button type="button" class="icon-btn" aria-label=${t('agents.files.copy_path')} title=${item.path}
        onClick=${() => copyText(item.path).then(() => toast(t('agents.copied')))}><${Icon} n="copy" /></button>`}
      ${!image && item.kind !== 'port' && html`<button type="button" class="icon-btn" aria-label=${t('common.refresh')} title=${t('common.refresh')} onClick=${() => setRevision(n => n + 1)}><${Icon} n="refresh" /></button>`}
      <button type="button" class="icon-btn" aria-label=${t('lightbox.close')} title=${t('lightbox.close')} onClick=${close}><${Icon} n="close" /></button>
    </div>
    ${image ? html`<${ImageItem} key=${previewKey(item)} item=${item} session=${session} />`
      : html`<div class="viewer-sheet"><${PreviewBody} key=${previewKey(item)} item=${item} session=${session} revision=${revision} onSelect=${it => openViewer([it], 0, session)} /></div>`}
    ${many && html`<button type="button" class="lightbox-nav prev" aria-label=${t('lightbox.prev')} onClick=${() => go(-1)}><${Icon} n="left" /></button>
      <button type="button" class="lightbox-nav next" aria-label=${t('lightbox.next')} onClick=${() => go(1)}><${Icon} n="right" /></button>`}
  </div>`;
}
