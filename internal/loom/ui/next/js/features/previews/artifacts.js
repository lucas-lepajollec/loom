// Artifacts are reconstructed from the discussion. Only their identity and
// label are stored with preview preferences.
const FORMATS = { html: 'html', htm: 'html', svg: 'svg', md: 'md', markdown: 'md' };
export function formatOf(language) {
  const key = String(language || '').toLowerCase();
  return Object.hasOwn(FORMATS, key) ? FORMATS[key] : '';
}
const MAX_DOCUMENT = 96 * 1024;

export function documentItem(language, source) {
  const format = formatOf(language), content = String(source || '').trim();
  if (!format || !content || content.length > MAX_DOCUMENT) return null;
  let hash = 2166136261;
  for (let i = 0; i < content.length; i++) hash = Math.imul(hash ^ content.charCodeAt(i), 16777619);
  const title = format === 'html' ? content.match(/<title[^>]*>([^<]{1,80})<\/title>/i)?.[1]
    : format === 'md' ? content.match(/^#\s+([^\r\n]{1,80})/m)?.[1] : null;
  return { kind: 'document', path: (hash >>> 0).toString(36) + '-' + content.length + '.' + format,
    format, content, label: title?.trim() || (format === 'md' ? 'Markdown' : format.toUpperCase()) };
}

export function discussionDocuments(text) {
  const documents = [], prose = [];
  let fence = null;
  for (const line of String(text || '').split(/\r?\n/)) {
    const match = line.match(/^ {0,3}(`{3,}|~{3,})(.*)$/);
    if (fence) {
      if (match && match[1][0] === fence.marker && match[1].length >= fence.width && !match[2].trim()) {
        const item = documentItem(fence.lang, fence.lines?.join('\n'));
        if (item) documents.push(item);
        if (documents.length > 20) documents.shift();
        fence = null;
      } else if (fence.lines) {
        fence.length += line.length + 1;
        if (fence.length > MAX_DOCUMENT) fence.lines = null;
        else fence.lines.push(line);
      }
    } else if (match) {
      const lang = match[2].trim().split(/\s+/)[0];
      fence = { marker: match[1][0], width: match[1].length, lang, length: 0, lines: formatOf(lang) ? [] : null };
    } else prose.push(line);
  }
  return { documents, prose: prose.join('\n') };
}

export function webPageItem(raw) {
  try {
    const url = new URL(raw);
    if (!['https:', 'http:'].includes(url.protocol) || url.username || url.password) return null;
    if (url.protocol === 'http:' && ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)
      && Number(url.port) >= 1024 && Number(url.port) <= 65535) {
      return { kind: 'port', port: Number(url.port), path: url.pathname + url.search + url.hash };
    }
    if (url.port || !url.hostname.includes('.') || url.hostname.endsWith('.local') || /^\d+(?:\.\d+){3}$/.test(url.hostname)) return null;
    return { kind: 'webpage', path: url.href, label: url.hostname };
  } catch { return null; }
}

export function renderedMarkdown(source) {
  const text = String(source || '');
  // A thematic break is ordinary Markdown. Hide only leading YAML metadata.
  return text.replace(/^\uFEFF?---[ \t]*\r?\n(?=[A-Za-z_][\w-]*:[ \t]*).*?\r?\n(?:---|\.\.\.)[ \t]*(?:\r?\n|$)/s, '');
}
