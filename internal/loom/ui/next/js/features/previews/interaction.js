import { resolvePreviewFileLink } from '../agents/panel-helpers.js';
import { documentItem, webPageItem } from './artifacts.js';

export function previewFromClick(event, workingDir) {
  if (event.defaultPrevented || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return null;
  const code = event.target.closest('[data-preview-code]');
  if (code) return documentItem(code.dataset.previewCode, code.closest('.code').querySelector('pre code')?.textContent);
  const web = event.target.closest('[data-preview-link]');
  if (web) return webPageItem(web.dataset.previewLink);
  const link = event.target.closest('a[data-file-href]');
  const path = link && resolvePreviewFileLink(link.dataset.fileHref, workingDir);
  if (!path) return null;
  event.preventDefault();
  return { kind: 'file', path };
}
