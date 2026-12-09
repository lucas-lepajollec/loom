import { discussionDocuments } from '../previews/artifacts.js';
// Fonctions pures du panneau latéral : bornage de largeur et extraction des
// chemins de documents/fichiers cités par un agent (conversation ou terminal CLI).

export const DEFAULT_PANEL_WIDTH = 360;
export const MIN_PANEL_WIDTH = 280;
export const MAX_PANEL_WIDTH = 780;

export function clampPanelWidth(w, viewport = typeof innerWidth === 'number' ? innerWidth : 1440) {
  const cap = Math.max(MIN_PANEL_WIDTH, Math.min(MAX_PANEL_WIDTH, Math.round(viewport * 0.65)));
  const n = Math.round(Number(w) || DEFAULT_PANEL_WIDTH);
  return Math.max(MIN_PANEL_WIDTH, Math.min(cap, n));
}

// Extensions de fichiers lisibles en aperçu (documents Markdown, config, code).
const DOC_EXT = /\.(?:md|mdx|markdown|txt|rst|json|ya?ml|toml|ini|conf|cfg|env|go|js|mjs|cjs|ts|tsx|jsx|py|rs|rb|java|kt|c|h|cc|cpp|hpp|cs|php|sh|bash|zsh|sql|html?|css|scss|png|jpe?g|webp|gif|avif|bmp|ico|mp4|webm|mov|m4v|mp3|wav|ogg|flac|m4a|pdf|obj|stl|ply|gltf|glb|svg|xml|csv|diff|patch|log)$/i;
const SPECIAL_NAMES = /(?:^|\/)(?:Dockerfile|Makefile|README|CHANGELOG|LICENSE|AGENTS\.md|CLAUDE\.md|GEMINI\.md)$/i;
const MD_EXT = /\.(?:md|mdx|markdown)$/i;

export const isMarkdownPath = p => MD_EXT.test(String(p || ''));

// Normalise un chemin cité par un agent vers un chemin relatif au dossier de la
// session quand c'est possible (requis par /sessions/:id/file-content de Codeman).
export function normalizeSessionPath(raw, workingDir = '') {
  let s = String(raw || '').trim();
  if (!s) return '';
  if (/^(?:https?:|mailto:|data:|javascript:|ftp:)/i.test(s) || s.startsWith('#')) return '';
  if (/^file:\/\//i.test(s)) {
    if (!/^file:\/\/(?:localhost)?\//i.test(s)) return '';
    s = s.replace(/^file:\/\/(?:localhost)?/i, '');
  }
  // Retire les ancres de lignes (#L12-L45, :12:3) et guillemets/ponctuation.
  s = s
    .replace(/^['"`(\[<]+|['"`)\]>,.;:!?]+$/g, '')
    .replace(/#L?\d+(?:-L?\d+)?$/i, '')
    .replace(/:\d+(?::\d+)?$/, '')
    .replace(/^['"`(\[<]+|['"`)\]>,.;:!?]+$/g, '');
  try { s = decodeURIComponent(s); } catch { /* A real filename may contain a literal percent. */ }
  s = s.replaceAll('\\', '/');
  if (!s || /[\u0000-\u001f]/.test(s) || s.startsWith('//') || s.split('/').includes('..')) return '';
  const root = String(workingDir || '').replace(/\/+$/, '');
  if (root && s.startsWith(root + '/')) s = s.slice(root.length + 1);
  s = s.replace(/^\.\//, '');
  if (!DOC_EXT.test(s) && !SPECIAL_NAMES.test(s)) return '';
  return s;
}

// Resolve links relative to the open document and keep relative paths inside
// their session. Absolute paths still go through the attachment permissions.
export function resolvePreviewFileLink(href, workingDir, source = '') {
  const link = String(href || '').split('#', 1)[0];
  if (!link) return '';
  if (!source || /^(?:\/|[a-z]+:)/i.test(link)) return normalizeSessionPath(link, workingDir);
  const parts = source.split('/').slice(0, -1);
  if (source.startsWith('/') && parts.length === 0) parts.push('');
  for (const part of link.split('/')) {
    if (part === '..') {
      if (parts.length <= (source.startsWith('/') ? 1 : 0)) return '';
      parts.pop();
    } else if (part && part !== '.') {
      parts.push(part);
    }
  }
  return normalizeSessionPath(parts.join('/'), workingDir);
}

// Extrait les URI d'hyperliens terminaux OSC 8 (\x1b]8;params;URI\x07 ou ST).
const OSC8_RE = /\x1b\]8;[^;\x07\x1b]*;([^\x07\x1b]+)(?:\x07|\x1b\\)/g;
export function extractOsc8Uris(raw) {
  const out = [];
  if (!raw || !raw.includes('\x1b]8;')) return out;
  for (const m of String(raw).matchAll(OSC8_RE)) {
    if (m[1]) out.push(m[1]);
  }
  return out;
}

const ANSI_RE = /\x1b(?:\][^\x07\x1b]*(?:\x07|\x1b\\)|\[[0-?]*[ -/]*[@-~]|[@-Z\\-_])/g;
export function stripAnsi(raw) {
  return String(raw || '').replace(ANSI_RE, '');
}

const MD_LINK_RE = /\[[^\]]{1,120}\]\(([^)\s]+)\)/g;
const CODE_PATH_RE = /`([^`\n]{2,220})`/g;
// Chemins bruts dans du texte (terminal ou prose) : file://..., chemins avec /,
// ou noms de fichiers Markdown autonomes.
const LINE_TOKEN_RE = /(?:file:\/\/(?:localhost)?\/[^\s"'`<>()\[\]]+|(?:https?:\/\/[^\s"'`<>()\[\]]+)|(?:(?:\.{1,2}\/|\/|[A-Za-z0-9_.-]+\/)[A-Za-z0-9_.@\/-]+\.[A-Za-z0-9]{1,10}(?:#L?\d+(?:-L?\d+)?|:\d+(?::\d+)?)?)|(?:\b[A-Za-z0-9_.-]+\.(?:md|mdx|markdown|png|jpe?g|webp|gif|svg|avif|bmp|ico|mp4|webm|mov|m4v|mp3|wav|ogg|flac|m4a|pdf|obj|stl|ply|gltf|glb|html?)\b(?:#L?\d+(?:-L?\d+)?|:\d+(?::\d+)?)?))/g;

// Trouve tous les liens de fichiers cliquables dans une ligne de texte (terminal xterm).
export function findFileLinksInLine(line, workingDir = '', knownPaths = []) {
  const out = [];
  const text = String(line || '');
  if (!text) return out;
  for (const m of text.matchAll(LINE_TOKEN_RE)) {
    const raw = m[0];
    const start = m.index;
    // Ignore les URLs web (capturées pour empêcher qu'un suffixe /foo.md matche).
    if (/^https?:\/\//i.test(raw)) continue;
    // Ignore les fragments précédés immédiatement par un caractère de mot ou ://.
    if (start > 0 && /[A-Za-z0-9_:@]/.test(text[start - 1])) continue;
    let path = normalizeSessionPath(raw, workingDir);
    if (!path) continue;
    // Si le chemin est un nom de fichier nu (ex: NOW.md) et qu'un chemin complet
    // récent se termine par /NOW.md, on le résout automatiquement.
    if (!path.includes('/') && knownPaths && knownPaths.length) {
      const hit = knownPaths.find(p => p === path || p.endsWith('/' + path));
      if (hit) path = hit;
    }
    const trimmed = raw.replace(/[.,;:!?)\]>'"]+$/, '');
    out.push({ start, end: start + trimmed.length, raw: trimmed, path });
  }
  return out;
}

// Extrait les fichiers et documents cités dans un texte arbitraire (buffer
// terminal ou message d'agent), les plus récents d'abord, Markdown en tête.
export function extractFilesFromText(text, workingDir = '', extraUris = []) {
  const seen = new Set();
  const docs = [];
  const others = [];
  const push = raw => {
    const p = normalizeSessionPath(raw, workingDir);
    if (!p || seen.has(p)) return;
    seen.add(p);
    if (isMarkdownPath(p)) docs.push(p);
    else others.push(p);
  };
  // Les URI OSC 8 les plus récentes d'abord (chemins complets file://...).
  for (let i = (extraUris || []).length - 1; i >= 0; i--) push(extraUris[i]);
  const clean = stripAnsi(text);
  // Parcourt du bas vers le haut pour prioriser les fichiers les plus récents.
  const lines = clean.split(/\r?\n/);
  for (let i = lines.length - 1; i >= 0; i--) {
    const line = lines[i];
    if (!line || line.length < 4) continue;
    for (const m of line.matchAll(MD_LINK_RE)) push(m[1]);
    for (const m of line.matchAll(CODE_PATH_RE)) {
      if (m[1].includes('/') || DOC_EXT.test(m[1])) push(m[1]);
    }
    for (const link of findFileLinksInLine(line, workingDir)) {
      // Évite de polluer avec un nom nu si un chemin complet du même fichier existe déjà.
      if (!link.path.includes('/') && [...seen].some(p => p.endsWith('/' + link.path))) continue;
      push(link.path);
    }
    if (docs.length + others.length >= 16) break;
  }
  return [...docs, ...others].slice(0, 8);
}

// Extrait les fichiers et documents cités dans les tours récents de l'agent,
// les plus récents d'abord, en mettant les fichiers Markdown en tête.
export function extractMentionedFiles(turns, workingDir = '') {
  const seen = new Set();
  const docs = [];
  const others = [];
  const push = raw => {
    const p = normalizeSessionPath(raw, workingDir);
    if (!p || seen.has(p)) return;
    seen.add(p);
    if (isMarkdownPath(p)) docs.push(p);
    else others.push(p);
  };
  const recent = (turns || []).slice(-6).reverse();
  for (const turn of recent) {
    const texts = [];
    if (turn.answer) texts.push(turn.answer);
    for (const item of [...(turn.items || []), ...(turn.work || [])].reverse()) {
      if (item && item.k === 'say' && item.text) texts.push(item.text);
    }
    for (const text of texts) {
      for (const m of text.matchAll(MD_LINK_RE)) push(m[1]);
      for (const m of text.matchAll(CODE_PATH_RE)) {
        if (m[1].includes('/') || DOC_EXT.test(m[1])) push(m[1]);
      }
      for (const link of findFileLinksInLine(text, workingDir)) {
        if (!link.path.includes('/') && [...seen].some(p => p.endsWith('/' + link.path))) continue;
        push(link.path);
      }
    }
    if (docs.length + others.length >= 12) break;
  }
  return [...docs, ...others].slice(0, 8);
}

export function extractUrlsFromText(text) {
  const urls = new Set();
  for (const m of stripAnsi(text).matchAll(/\bhttp:\/\/[^\s<>"'`()\x1b]+/gi)) {
    try {
      const u = new URL(m[0].replace(/[.,;!\]]+$/, ''));
      if (!['localhost','127.0.0.1','[::1]'].includes(u.hostname) || u.username || u.password) continue;
      if (Number(u.port) >= 1024 && Number(u.port) <= 65535) urls.add(u.href);
    } catch { /* Ignore malformed terminal fragments. */ }
    if (urls.size >= 16) break;
  }
  return [...urls];
}

export const extractPreviewPortsFromText = text => [...new Set(extractUrlsFromText(text).map(s => Number(new URL(s).port)))];

// Fichiers d'un texte, dans l'ordre où ils apparaissent (liens Markdown, code
// en ligne, chemins nus), sans doublon.
function filesInText(text, workingDir, out) {
  const push = raw => {
    const p = normalizeSessionPath(raw, workingDir);
    if (p && !out.includes(p)) out.push(p);
  };
  for (const m of text.matchAll(MD_LINK_RE)) push(m[1]);
  for (const m of text.matchAll(CODE_PATH_RE)) {
    if (m[1].includes('/') || DOC_EXT.test(m[1])) push(m[1]);
  }
  for (const link of findFileLinksInLine(text, workingDir)) {
    if (!link.path.includes('/') && out.some(p => p.endsWith('/' + link.path))) continue;
    push(link.path);
  }
}

// Fichiers qui se regardent plutôt qu'ils ne se lisent comme du code.
export const VISUAL_EXT = /\.(?:png|jpe?g|webp|gif|avif|bmp|svg|pdf|mp4|webm|mov|m4v|mp3|wav|ogg|flac|m4a|obj|stl|ply|gltf|glb|md|mdx|markdown|html?|csv)$/i;
export function visualEdits(turn, workingDir = '') {
  const out = [];
  for (const e of turn?.edits || []) {
    const p = normalizeSessionPath(e.relPath || e.path || '', workingDir);
    if (p && VISUAL_EXT.test(p) && !out.includes(p)) out.push(p);
  }
  return out;
}

// Ce qu'une réponse montre sous son texte : d'abord ce que l'agent a envoyé
// avec loom_show, puis les fichiers cités, les images qu'il a écrites et les
// sites locaux qu'il nomme. Sans doublon, douze au plus.
const SHOWN_IMAGE = /\.(?:png|jpe?g|webp|gif|avif|bmp|svg)$/i;
export function turnPreviewItems(turn, workingDir = '', extra = []) {
  const out = [], seen = new Set();
  const add = it => {
    const key = JSON.stringify([it.kind, it.kind === 'port' ? it.target || 'local' : '', it.port || 0, it.path || '']);
    if (!seen.has(key)) { seen.add(key); out.push(it); }
  };
  for (const it of extra || []) {
    if (it?.kind === 'file' && it.path) add({ kind: 'file', path: normalizeSessionPath(it.path, workingDir) || it.path, ...(it.label ? { label: it.label } : {}) });
    else if (it?.kind === 'port' && it.port) add({ kind: 'port', port: it.port, path: it.path || '/', ...(it.target && it.target !== 'local' ? { target: it.target } : {}), ...(it.label ? { label: it.label } : {}) });
  }
  for (const p of extractMentionedFiles([turn], workingDir)) add({ kind: 'file', path: p });
  for (const p of visualEdits(turn, workingDir)) if (SHOWN_IMAGE.test(p)) add({ kind: 'file', path: p });
  const says = [turn?.answer, ...(turn?.items || []).filter(x => x && x.k === 'say').map(x => x.text)].filter(Boolean).join('\n');
  for (const href of extractUrlsFromText(says)) {
    const u = new URL(href);
    add({ kind: 'port', port: Number(u.port), path: u.pathname + u.search + u.hash });
  }
  return out.slice(0, 12);
}

const turnCache = new Map();

// Tout ce qu'une session a cité, tour par tour : fichiers des réponses,
// fichiers modifiés et applications locales (URL localhost). Chaque mention
// porte l'heure de son tour, pour ranger les aperçus du plus récent au plus
// ancien. Un tour déjà lu n'est pas relu.
export function collectTurnMentions(turns, workingDir = '') {
  const out = [];
  (turns || []).forEach((turn, i) => {
    if (!turn) return;
    const at = turn.end || turn.start || i + 1;
    const sig = [workingDir, turn.key, turn.start, turn.end, turn.answer?.length || 0, (turn.items || []).length, (turn.edits || []).length, turn.prompt?.length || 0].join('|');
    let found = turnCache.get(sig);
    if (!found) {
      const files = [], says = [turn.answer, ...(turn.items || []).filter(x => x && x.k === 'say').map(x => x.text)].filter(Boolean);
      const documents = [];
      for (const text of says) {
        const parsed = discussionDocuments(text);
        documents.push(...parsed.documents);
        filesInText(parsed.prose, workingDir, files);
      }
      // Un fichier modifié n'est un aperçu que s'il se regarde (image, PDF,
      // document…) : le code changé reste dans « Fichiers modifiés », sauf
      // si la réponse le cite.
      for (const p of visualEdits(turn, workingDir)) if (!files.includes(p)) files.push(p);
      const urls = extractUrlsFromText([turn.prompt, ...says, ...(turn.items || []).map(x => x?.full || '')].filter(Boolean).join('\n'));
      found = { files, urls, documents };
      if (turnCache.size > 2000) turnCache.clear();
      turnCache.set(sig, found);
    }
    for (const item of found.documents) out.push({ item, at });
    for (const path of found.files) out.push({ item: { kind: 'file', path }, at });
    for (const href of found.urls) {
      const u = new URL(href);
      out.push({ item: { kind: 'port', port: Number(u.port), path: u.pathname + u.search + u.hash }, at });
    }
  });
  return out;
}
