// Ouvrir un aperçu : un site local demande un accès au port, un fichier hors
// du dossier de la session est déclaré comme pièce jointe. Partagé par la
// visionneuse plein écran et les épingles.
import { html, useState, useEffect } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { get, post, request } from '../../core/api.js';
import { api } from '../agents/client.js';
import { matchRenderer } from './renderers.js';
import { appPath, previewFileURL, useAgentFiles } from './navigation.js';
import { previewKey } from './deck.js';
import { useOrchestrationLive } from '../agents/orchestration.js';

export const itemTitle = item => item.label || (item.kind === 'port' ? ':' + item.port + (item.path && item.path !== '/' ? item.path : '')
  : String(item.path || '').split('/').pop());

const grants = new Map();

// Renvoie { item, grant } prêts pour l'afficheur, ou lève une erreur lisible.
export async function prepareItem(raw, session) {
  if (raw.kind === 'port') {
    const item = { ...raw, target: raw.target || 'local', path: appPath(raw.path || '/') || '/' };
    const key = JSON.stringify([item.target, item.port]);
    const known = grants.get(key);
    if (known && known.expires * 1000 > Date.now()) return { item, grant: { preview: known, url: known.origin + item.path } };
    const open = () => post('/api/previews', { action: 'open', target: item.target, port: item.port, path: item.path, consent: true });
    let r = await open();
    // Une seule adresse d'aperçu configurée (LOOM_PREVIEW_BIND) : le site
    // précédent laisse sa place au nouveau.
    if (!r.ok && grants.size) {
      for (const [k, p] of grants) { await post('/api/previews', { action: 'close', id: p.id }).catch(() => {}); grants.delete(k); }
      r = await open();
    }
    if (!r.ok) throw new Error(r.error || t('previews.failed'));
    grants.set(key, r.preview);
    return { item, grant: r };
  }
  if (raw.kind === 'file' && raw.path.startsWith('/') && useAgentFiles(raw, session)) {
    const probe = await request(previewFileURL(raw, session), { method: 'HEAD', timeout: 15000 });
    // Hors du dossier de la session, le moteur répond 403 ou 404 : le fichier
    // passe alors par les permissions de pièce jointe.
    if (probe.status === 404 || probe.status === 403) {
      const a = await api.registerPreviewAttachment(session.id, raw.path);
      if (typeof a?.attachmentId !== 'string' || !a.attachmentId) throw new Error(t('preview.file_missing'));
      return { item: { ...raw, attachmentId: a.attachmentId }, grant: null };
    }
  }
  return { item: raw, grant: null };
}

// Afficheur d'un élément (image, PDF, code, site…), chargé à la demande.
export function PreviewBody({ item: raw, session, compact = false, revision = 0, onSelect }) {
  const [ready, setReady] = useState(null), [loaded, setView] = useState(null), [error, setError] = useState('');
  const renderer = matchRenderer(raw);
  const key = previewKey(raw);
  useEffect(() => {
    let live = true;
    setReady(null); setView(null); setError('');
    if (!renderer) { setError(t('preview.unsupported')); return; }
    Promise.all([prepareItem(raw, session), renderer.load()])
      .then(([prepared, view]) => { if (live) { setReady(prepared); setView(() => view); } })
      .catch(e => { if (live) setError(e.status === 404 ? t('preview.file_missing') : e.message); });
    return () => { live = false; };
  }, [key, session.id, revision]);
  if (error) return html`<p class="up-status" role="alert">${error}</p>`;
  const View = loaded;
  if (!ready || !View) return html`<p class="up-status" role="status">${t('connections.mcp.loading')}</p>`;
  const fileURL = path => previewFileURL(ready.item, session, path);
  return html`<div class=${'pv-body up-tab' + (compact ? ' compact' : '')}><${View} item=${ready.item} renderer=${renderer} grant=${ready.grant} session=${session}
    fileURL=${fileURL} select=${it => onSelect?.(it)} onUnavailable=${() => setError(t('preview.file_missing'))} /></div>`;
}

// Éléments qu'un agent a montrés avec loom_show, rangés par heure.
export function useShownItems(sessionId) {
  const [items, setItems] = useState([]);
  useOrchestrationLive();
  useEffect(() => {
    if (!sessionId) return;
    let revision = 0;
    const load = async () => {
      const current = ++revision;
      try {
        const r = await get('/api/previews/session?session_id=' + encodeURIComponent(sessionId));
        if (current === revision) setItems(Array.isArray(r.previews) ? r.previews : []);
      } catch { /* La liste précédente reste pendant une reconnexion. */ }
    };
    const event = e => { if (!e.detail || e.detail === sessionId) load(); };
    window.addEventListener('loom:preview', event); load();
    return () => { revision++; window.removeEventListener('loom:preview', event); };
  }, [sessionId]);
  return items;
}
