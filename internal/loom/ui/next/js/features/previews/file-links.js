function normalizeSessionPath(raw, workingDir = '') {
  const s = String(raw || '').trim().replace(/^file:\/\//i, '');
  if (!s) return '';
  if (s.startsWith('/') || /^[a-zA-Z]:[\\/]/.test(s)) return s;
  if (!workingDir) return s;
  return workingDir.replace(/\/+$/, '') + '/' + s.replace(/^\.\//, '');
}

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
