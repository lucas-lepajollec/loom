import { t } from '../core/i18n.js';
// Visionneuse d'images plein écran, partagée par les champs de saisie et les
// messages : clic sur une miniature, flèches pour passer d'une image à
// l'autre, clic sur l'image pour la voir à 100 %, Échap pour fermer.
import { html, createStore, useStore, useEffect, useLayoutEffect, useRef, useState, cls } from '../core/lib.js';
import { Icon } from './icons.js';
import { Portal } from './dialog.js';

export const lightbox = createStore({ items: [], index: 0 });

// items : [{ src, name }] ; index : l'image ouverte en premier.
export const openImages = (items, index = 0) => {
  const list = (items || []).filter(it => it && it.src);
  if (list.length) lightbox.set({ items: list, index: Math.min(Math.max(0, index), list.length - 1) });
};
const close = () => lightbox.set({ items: [], index: 0 });

export const IMAGE_EXT = /\.(?:png|jpe?g|gif|webp|avif|bmp|svg)$/i;

export function Lightbox() {
  const { items, index } = useStore(lightbox);
  if (!items.length) return null;
  return html`<${Portal}><${Viewer} items=${items} index=${index} /></${Portal}>`;
}

function Viewer({ items, index }) {
  const item = items[index], many = items.length > 1;
  const [full, setFull] = useState(false), [failed, setFailed] = useState(false);
  const box = useRef(), previous = useRef(document.activeElement);
  const go = d => lightbox.set({ index: (index + d + items.length) % items.length });
  useEffect(() => { setFull(false); setFailed(false); }, [item.src]);
  useLayoutEffect(() => {
    const key = e => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); }
      else if (many && e.key === 'ArrowLeft') { e.preventDefault(); go(-1); }
      else if (many && e.key === 'ArrowRight') { e.preventDefault(); go(1); }
    };
    document.addEventListener('keydown', key, true);
    return () => document.removeEventListener('keydown', key, true);
  }, [index, items]);
  useEffect(() => { box.current?.focus({ preventScroll: true }); return () => { if (previous.current?.isConnected) previous.current.focus(); }; }, []);
  return html`<div class="lightbox" ref=${box} tabIndex="-1" role="dialog" aria-modal="true" aria-label=${item.name || t('lightbox.title')}
    onClick=${e => { if (e.target === e.currentTarget || e.target.classList.contains('lightbox-stage')) close(); }}>
    <div class="lightbox-bar">
      <span class="lightbox-name trunc" title=${item.name}>${item.name}</span>
      ${many && html`<span class="lightbox-count">${index + 1} / ${items.length}</span>`}
      <a class="icon-btn" href=${item.src} download=${item.name || ''} aria-label=${t('lightbox.download')} title=${t('lightbox.download')}><${Icon} n="download" /></a>
      <button type="button" class="icon-btn" aria-label=${t('lightbox.close')} title=${t('lightbox.close')} onClick=${close}><${Icon} n="close" /></button>
    </div>
    <div class=${cls('lightbox-stage', full && 'full')}>
      ${failed ? html`<p class="lightbox-error">${t('preview.media_error')}</p>`
        : html`<img key=${item.src} src=${item.src} alt=${item.name || ''} title=${full ? t('lightbox.fit') : t('lightbox.actual')}
          onClick=${() => setFull(!full)} onError=${() => setFailed(true)} />`}
    </div>
    ${many && html`<button type="button" class="lightbox-nav prev" aria-label=${t('lightbox.prev')} onClick=${() => go(-1)}><${Icon} n="left" /></button>
      <button type="button" class="lightbox-nav next" aria-label=${t('lightbox.next')} onClick=${() => go(1)}><${Icon} n="right" /></button>`}
  </div>`;
}

// Miniature cliquable ; si l'image ne se charge pas, la puce fournie la remplace.
export function Thumb({ src, name, class: c, onOpen, onFail, fallback = null }) {
  const [failed, setFailed] = useState(false);
  useEffect(() => setFailed(false), [src]);
  if (!src || failed) return fallback;
  return html`<button type="button" class=${c} title=${name} aria-label=${t('lightbox.open', { name })} onClick=${onOpen}>
    <img src=${src} alt="" loading="lazy" onError=${() => { setFailed(true); onFail?.(); }} /></button>`;
}

// Octets d'un fichier de cette machine, par son chemin absolu (dépôts des Discussions).
export const machineFileURL = path => '/api/files/raw?' + new URLSearchParams({ path: String(path).replace(/^\/+/, ''), machine: 'local', scope: 'machine' });
