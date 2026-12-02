// Tours d'une conversation d'agent, à partir des blocs que Codeman
// reconstitue (prompt, réponses, statuts, outils) et de son historique des
// modifications de fichiers. Sans dépendance au rendu : testé seul.
//
// Un tour = la demande, puis ce que l'agent a dit et fait en route, puis sa
// réponse finale. Pendant le tour, tout est visible ; une fois fini, le
// travail se replie sous « A travaillé … » au-dessus de la réponse.

const ms = v => (typeof v === 'number' ? v : Date.parse(v || '')) || 0;

// Première ligne utile d'un bloc d'outil ou de statut (Codex, écran).
export function stepLabel(text) {
  const line = String(text || '').split('\n').map(l => l.trim()).find(Boolean) || '';
  return line.length > 160 ? line.slice(0, 159) + '…' : line;
}

/**
 * @param blocks  messages de `last-response?context=full`
 * @param edits   entrées de `/edits` ({ id, ts, relPath, added, removed, … })
 * @param live    la session travaille encore sur le dernier tour
 */
export function buildTurns(blocks, edits = [], live = false) {
  const turns = [];
  for (const b of blocks || []) {
    if (!b || typeof b.text !== 'string') continue;
    if (b.role === 'user' || b.kind === 'prompt') {
      turns.push({ key: 't' + turns.length, prompt: b.text, start: ms(b.timestamp), items: [], end: ms(b.timestamp), edits: [] });
      continue;
    }
    const turn = turns[turns.length - 1];
    if (!turn) continue; // bannière du CLI avant la première demande
    const at = ms(b.timestamp);
    if (at) turn.end = Math.max(turn.end, at);
    if (b.kind === 'thinking') {
      if (b.text.trim()) turn.items.push({ k: 'think', text: b.text, at });
    } else if (b.kind === 'tool' || b.kind === 'status') {
      const label = stepLabel(b.text);
      if (label) turn.items.push({ k: 'step', kind: b.kind, text: label, full: b.text, tool: b.tool || null });
    } else if (b.text.trim()) turn.items.push({ k: 'say', text: b.text, at });
  }
  // Les modifications de fichiers se rangent dans le tour où elles ont eu lieu.
  const sorted = [...(edits || [])].filter(e => e && e.ts).sort((a, b) => a.ts - b.ts);
  turns.forEach((turn, i) => {
    const next = turns[i + 1]?.start || Infinity;
    turn.edits = sorted.filter(e => e.ts >= turn.start && e.ts < next);
  });
  turns.forEach((turn, i) => {
    turn.live = live && i === turns.length - 1;
    // La réponse finale est la dernière prise de parole d'un tour fini.
    const lastSay = turn.items.map(x => x.k).lastIndexOf('say');
    turn.answer = !turn.live && lastSay >= 0 ? turn.items[lastSay].text : '';
    turn.work = !turn.live && lastSay >= 0 ? turn.items.filter((_, n) => n !== lastSay) : turn.items;
    turn.ms = turn.end > turn.start ? turn.end - turn.start : 0;
  });
  return turns;
}

// Fichiers modifiés d'un tour : un fichier par chemin, totaux cumulés.
export function changedFiles(edits) {
  const files = new Map();
  for (const e of edits || []) {
    const key = e.relPath || e.path;
    const f = files.get(key) || { path: key, added: 0, removed: 0, created: false, ids: [] };
    f.added += e.added || 0; f.removed += e.removed || 0; f.created ||= !!e.created; f.ids.push(e.id);
    files.set(key, f);
  }
  const list = [...files.values()];
  return { files: list, added: list.reduce((n, f) => n + f.added, 0), removed: list.reduce((n, f) => n + f.removed, 0) };
}

// « 2 min 14 s », « 48 s ».
export function duration(msValue) {
  const s = Math.max(0, Math.round(msValue / 1000));
  if (s < 60) return s + ' s';
  const m = Math.floor(s / 60), r = s % 60;
  if (m < 60) return r ? `${m} min ${r} s` : `${m} min`;
  const h = Math.floor(m / 60), rm = m % 60;
  return rm ? `${h} h ${rm} min` : `${h} h`;
}

// The captured pane is displayed as bounded, plain text.
export function terminalExcerpt(value) {
  return String(value || '')
    .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, '')
    .replace(/\x1b\[[0-?]*[ -/]*[@-~]|\x1b[()][A-Za-z0-9]/g, '')
    .replace(/\r\n?/g, '\n').replace(/[\x00-\x08\x0b-\x1f\x7f]/g, '')
    .trim().slice(-4000);
}
