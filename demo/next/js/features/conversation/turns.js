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
    // Une commande / ou ! lancée par l'utilisateur : son propre tour, sans
    // travail de l'agent, avec ce que le CLI a affiché.
    if (b.kind === 'command') {
      if (QUIET_OUTPUT.test((b.tool?.output || '').trim())) continue;
      turns.push({ key: 't' + turns.length, prompt: '', command: { text: b.text, name: b.tool?.name || b.text.split(' ')[0], args: b.tool?.input || '', output: b.tool?.output || '' },
        start: ms(b.timestamp), items: [], end: ms(b.timestamp), edits: [] });
      continue;
    }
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
    } else if (b.kind === 'plan') {
      if (b.text.trim()) turn.items.push({ k: 'plan', text: b.text, at });
    } else if (b.kind === 'compact') {
      turn.items.push({ k: 'compact', at });
    } else if (b.kind === 'tool' || b.kind === 'status') {
      const label = stepLabel(b.text);
      if (label) turn.items.push({ k: 'step', kind: b.kind, text: label, full: b.text, tool: b.tool || null, family: toolFamily(b.tool?.name), at });
    } else if (b.text.trim()) turn.items.push({ k: 'say', text: b.text, at });
  }
  // Les modifications de fichiers se rangent dans le tour où elles ont eu lieu.
  const sorted = [...(edits || [])].filter(e => e && e.ts).sort((a, b) => a.ts - b.ts);
  turns.forEach((turn, i) => {
    const next = turns[i + 1]?.start || Infinity;
    turn.edits = sorted.filter(e => e.ts >= turn.start && e.ts < next);
  });
  turns.forEach((turn, i) => {
    turn.live = live && i === turns.length - 1 && !turn.command;
    // Durée de chaque réflexion : jusqu'à l'élément suivant.
    turn.items.forEach((x, n) => {
      if (x.k !== 'think' || !x.at) return;
      const next = turn.items.slice(n + 1).find(y => y.at)?.at || (turn.live ? 0 : turn.end);
      if (next > x.at) x.ms = next - x.at;
    });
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

// Sorties de commande sans intérêt : un menu fermé sans rien changer.
const QUIET_OUTPUT = /^(?:⎿\s*)?(Cancelled|Kept model as .*|Exited \/\S+ command|Dismissed|.{0,40} dialog dismissed)$/i;

// Famille d'un outil, pour son visuel et le résumé d'un groupe d'étapes.
const FAMILIES = [
  ['shell', /^(bash|shell|run_command|exec_command|command_status|send_command_input|monitor|taskstop|killshell|bashoutput)$/i],
  ['read', /^(read|view_file|read_file|view_file_outline|view_code_item|list_dir|ls|notebookread)$/i],
  ['edit', /^(edit|write|multiedit|notebookedit|write_to_file|replace_file_content|multi_replace_file_content|edit_file|apply_patch)$/i],
  ['search', /^(grep|glob|grep_search|find_by_name|codebase_search|search|toolsearch)$/i],
  ['web', /^(websearch|webfetch|search_web|read_url_content|web_search|browser_\w+)$/i],
  ['agent', /^(agent|task|spawn_agent|subagent|send_input|wait_agent)$/i],
  ['image', /^(viewimage|view_image|generate_image)$/i],
  ['plan', /^(todowrite|taskcreate|taskupdate|update_plan|manage_task|task_boundary)$/i],
  ['ask', /^(askuserquestion|ask_question|request_user_input)$/i],
];
export function toolFamily(name) {
  const n = String(name || '');
  if (/^mcp__|\//.test(n)) return 'mcp';
  for (const [family, re] of FAMILIES) if (re.test(n)) return family;
  return n ? 'tool' : 'status';
}

// Regroupe les étapes d'outil consécutives : « A lu 3 fichiers · lancé
// 2 commandes ». Une étape isolée reste seule ; le texte de l'agent, la
// réflexion et les plans coupent un groupe.
export function groupWork(items) {
  const out = [];
  let run = [];
  const flush = () => {
    if (run.length > 1) out.push({ k: 'group', items: run });
    else out.push(...run);
    run = [];
  };
  for (const x of items) {
    if (x.k === 'step') run.push(x);
    else { flush(); out.push(x); }
  }
  flush();
  return out;
}

// Comptes par famille d'un groupe, dans l'ordre où elles apparaissent.
export function groupCounts(items) {
  const counts = new Map();
  for (const x of items) counts.set(x.family || 'tool', (counts.get(x.family || 'tool') || 0) + 1);
  return [...counts];
}
