// Onglet Aperçu du panneau : seulement les éléments épinglés, en grille.
// Chacun s'agrandit en plein écran ou se désépingle. La carte n'est qu'un
// aperçu figé : la molette fait défiler l'onglet, un clic ouvre en grand.
import { html, useStore } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { Icon } from '../../ui/icons.js';
import { PreviewBody, itemTitle } from './open.js';
import { previewKey } from './deck.js';
import { matchRenderer } from './renderers.js';
import { pins, pinsOf, togglePin } from './pins.js';
import { openViewer } from './viewer.js';

export function PinnedPreviews({ session }) {
  const list = useStore(pins, s => pinsOf(s, session.id));
  return html`<div class=${'pv-pins' + (list.length === 1 ? ' one' : '')}>${list.map((item, i) => html`<section key=${previewKey(item)} class="pv-pin">
    <header class="pv-pin-h">
      <${Icon} n=${matchRenderer(item)?.icon || 'file'} />
      <b class="trunc" title=${item.path || itemTitle(item)}>${itemTitle(item)}</b>
      <button type="button" class="icon-btn" aria-label=${t('viewer.expand')} title=${t('viewer.expand')} onClick=${() => openViewer(list, i, session)}><${Icon} n="expand" /></button>
      <button type="button" class="icon-btn" aria-label=${t('viewer.unpin')} title=${t('viewer.unpin')} onClick=${() => togglePin(session.id, item)}><${Icon} n="close" /></button>
    </header>
    <div class="pv-pin-body" role="button" tabindex="0" aria-label=${t('viewer.expand') + ' · ' + itemTitle(item)}
      onClick=${() => openViewer(list, i, session)} onKeyDown=${e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); openViewer(list, i, session); } }}>
      <${PreviewBody} item=${item} session=${session} compact onSelect=${it => openViewer([it], 0, session)} />
    </div>
  </section>`)}</div>`;
}
