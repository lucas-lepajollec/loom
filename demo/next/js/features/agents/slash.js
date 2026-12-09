// Menu « / » du composer : les commandes du CLI de la session (intégrées,
// personnalisées du projet et de l'utilisateur, skills), lues par le moteur.
// Entrée lance une commande qui n'attend rien ou dont l'argument est
// facultatif ; Tab l'écrit dans le composer pour la compléter. /model,
// /effort et /mode ouvrent leur choix ici même, comme dans le CLI, et rien
// ne part tant que le choix n'est pas validé. Rien n'est envoyé au CLI pour
// découvrir les commandes.
import { t } from '../../core/i18n.js';
import { html, useState, useEffect, useRef, cls } from '../../core/lib.js';
import { Icon } from '../../ui/icons.js';
import { toast } from '../../ui/dialog.js';
import { api } from './client.js';
import { supportsControls, loadModels, isCurrentModel, effortName, modeName, modeNote, friendly } from './controls.js';

const cache = new Map();
export function loadCommands(sessionId) {
  if (!cache.has(sessionId)) {
    cache.set(sessionId, api.commands(sessionId).then(r => r?.commands || []).catch(() => []).finally(() => cache.delete(sessionId)));
  }
  return cache.get(sessionId);
}

// Commandes qui correspondent au premier mot tapé (« /mo » → /model…).
export function matchCommands(list, text) {
  const m = /^\/(\S*)$/.exec(text || '');
  if (!m) return null;
  const q = m[1].toLowerCase();
  const name = c => c.name.replace(/^[/$]/, '').toLowerCase();
  const hits = (list || []).filter(c => !q || name(c).includes(q));
  hits.sort((a, b) => (name(b).startsWith(q) ? 1 : 0) - (name(a).startsWith(q) ? 1 : 0));
  return hits.slice(0, 60);
}

const GROUP = { builtin: 'agents.slash.builtin', custom: 'agents.slash.custom', skill: 'agents.slash.skill' };

// Le choix qu'une commande ouvre dans le menu, quand Loom sait le faire sans
// passer par l'écran du CLI.
function pickerOf(c, session) {
  if (!supportsControls(session) || !session.pid || c.group !== 'builtin') return null;
  const c0 = session.controls || {};
  if (c0.pickers?.length) return null;
  if (c.name === '/model') return 'model';
  if (c.name === '/effort' && c0.efforts?.length) return 'effort';
  if (c.name === '/mode' && c0.modes?.length) return 'mode';
  return null;
}

// Hook du composer : ouvre la liste, suit la sélection et intercepte les
// touches. Renvoie le rendu et le gestionnaire de clavier.
export function useSlash({ session, text, setText, onSend, working, menuOpen }) {
  const sessionId = session.id;
  const [list, setList] = useState(null);
  const [index, setIndex] = useState(0);
  const [closed, setClosed] = useState('');
  // Choix ouvert : { kind, text, items, index, effort, busy }.
  const [panel, setPanel] = useState(null);
  // Commande envoyée dont le CLI ouvre peut-être un menu : la liste reste à
  // sa place le temps que la carte du menu prenne le relais.
  const [opening, setOpening] = useState('');
  useEffect(() => { setList(null); setPanel(null); setOpening(''); }, [sessionId]);
  useEffect(() => { if (menuOpen) setOpening(''); }, [menuOpen]);
  useEffect(() => {
    if (!opening) return undefined;
    const timer = setTimeout(() => setOpening(''), 3500);
    return () => clearTimeout(timer);
  }, [opening]);
  const commandQuery = /^\/\S*$/.test(text || '');
  useEffect(() => {
    if (!commandQuery) { setList(null); return undefined; }
    let active = true;
    loadCommands(sessionId).then(rows => { if (active) setList(rows); });
    return () => { active = false; };
  }, [commandQuery, sessionId]);
  // Taper autre chose referme le choix.
  useEffect(() => { if (panel && text !== panel.text) setPanel(null); }, [text]);
  const items = closed === text ? null : matchCommands(list, text);
  const open = (!!items && list !== null) || !!panel;
  useEffect(() => { setIndex(0); }, [text]);
  const ctl = session.controls || {};
  const model = session.displayModel?.model || ctl.model;

  const openPanel = async (kind, name) => {
    const base = { kind, text: name, index: 0, effort: ctl.effort || '', busy: false };
    if (kind === 'effort') {
      const efforts = ctl.efforts || [];
      setPanel({ ...base, items: efforts.map(e => ({ value: e, label: effortName(e), on: e === ctl.effort })), index: Math.max(0, efforts.indexOf(ctl.effort)) });
      return;
    }
    if (kind === 'mode') {
      const modes = ctl.modes || [];
      setPanel({ ...base, items: modes.map(m => ({ value: m, label: modeName(m), note: modeNote(m), on: m === ctl.mode })), index: Math.max(0, modes.indexOf(ctl.mode)) });
      return;
    }
    setPanel({ ...base, items: null });
    try {
      const models = await loadModels(session);
      const rows = models.map(m => ({ value: m.label, label: m.label, note: m.hint, on: isCurrentModel(m, model) }));
      setPanel(p => p && p.kind === 'model' && { ...p, items: rows, index: Math.max(0, rows.findIndex(r => r.on)) });
    } catch (e) { toast(friendly(e), 'err'); setPanel(null); }
  };

  const apply = async (row, effort) => {
    if (!panel || panel.busy || !row) return;
    const req = panel.kind === 'model' ? { model: row.value, ...(effort && effort !== ctl.effort ? { effort } : {}) }
      : panel.kind === 'effort' ? { effort: row.value } : { mode: row.value };
    // Rien ne change : le choix se referme sans rien envoyer.
    if (row.on && !req.effort) { setPanel(null); setText(''); return; }
    setPanel(p => p && { ...p, busy: true });
    try { await api.controls(sessionId, req); setPanel(null); setText(''); }
    catch (e) { toast(friendly(e), 'err'); setPanel(p => p && { ...p, busy: false }); }
  };

  const pick = (c, send) => {
    const kind = pickerOf(c, session);
    if (kind) { setText(c.name); openPanel(kind, c.name); return; }
    if (send && c.mode === 'send') { setText(''); setOpening(c.name); onSend(c.name); return; }
    setText(c.name + ' ');
    setClosed(c.name + ' ');
  };

  const efforts = ctl.efforts || [];
  const stepEffort = d => setPanel(p => {
    if (!p || !efforts.length) return p;
    const i = Math.max(0, efforts.indexOf(p.effort));
    return { ...p, effort: efforts[Math.min(efforts.length - 1, Math.max(0, i + d))] };
  });
  // Le modèle et l'effort ne changent qu'entre deux tours.
  const blocked = panel && panel.kind !== 'mode' && working;

  const onPanelKey = e => {
    const n = panel.items?.length || 0;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (n) setPanel(p => ({ ...p, index: (p.index + (e.key === 'ArrowDown' ? 1 : n - 1)) % n }));
      return true;
    }
    if (panel.kind === 'model' && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) {
      e.preventDefault(); stepEffort(e.key === 'ArrowRight' ? 1 : -1); return true;
    }
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
      e.preventDefault();
      if (!blocked && n) apply(panel.items[Math.min(panel.index, n - 1)], panel.effort);
      return true;
    }
    if (e.key === 'Escape' || (e.key === 'Backspace' && text === panel.text)) {
      e.preventDefault(); setPanel(null); setText('/'); return true;
    }
    if (e.key === 'Tab') { e.preventDefault(); return true; }
    return false;
  };

  const onKeyDown = e => {
    if (panel) return onPanelKey(e);
    if (opening && e.key === 'Escape') { setOpening(''); return false; }
    if (!open || !items.length) return false;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const n = items.length;
      setIndex(i => (i + (e.key === 'ArrowDown' ? 1 : n - 1)) % n);
      return true;
    }
    if (e.key === 'Tab' || (e.key === 'Enter' && !e.shiftKey && !e.isComposing)) {
      e.preventDefault();
      pick(items[Math.min(index, items.length - 1)], e.key === 'Enter');
      return true;
    }
    if (e.key === 'Escape') { e.preventDefault(); setClosed(text); return true; }
    return false;
  };

  const view = panel ? html`<${Picker} panel=${panel} efforts=${efforts} blocked=${blocked}
      onBack=${() => { setPanel(null); setText('/'); }} onHover=${i => setPanel(p => ({ ...p, index: i }))}
      onEffort=${v => setPanel(p => ({ ...p, effort: v }))} onPick=${row => apply(row, panel.effort)} />`
    : open ? html`<div class="cm-slash pop" role="listbox" aria-label=${t('agents.slash.title')}>
    ${items.length ? items.map((c, i) => {
      const head = i === 0 || items[i - 1].group !== c.group;
      return html`${head && html`<div class="cm-slash-h" role="presentation">${t(GROUP[c.group] || GROUP.builtin)}</div>`}
        <button type="button" role="option" key=${c.name} aria-selected=${String(i === index)} class=${cls('item cm-slash-i', i === index && 'on')}
          onMouseDown=${e => e.preventDefault()} onMouseEnter=${() => setIndex(i)} onClick=${() => pick(c, true)}>
          <span class="mono cm-slash-n">${c.name}${c.args && html` <small>${c.args}</small>`}</span>
          <span class="cm-slash-d trunc">${c.description || ''}</span>
        </button>`;
    }) : html`<span class="cm-slash-none">${t('agents.slash.empty')}</span>`}
  </div>` : opening && !menuOpen ? html`<div class="cm-slash pop cm-pick" role="status">
    <div class="cm-pick-h"><span class="mono">${opening}</span><span class="spinner"></span></div>
  </div>` : null;
  return { view, onKeyDown, open };
}

const TITLES = { model: 'agents.ctl.model', effort: 'agents.ctl.effort', mode: 'agents.ctl.mode_label' };

// Le choix d'une commande, dans le menu : la liste, l'effort réglé avec ←/→
// pour /model, et la touche qui valide.
function Picker({ panel, efforts, blocked, onBack, onHover, onEffort, onPick }) {
  const rows = panel.items;
  const list = useRef();
  useEffect(() => { list.current?.querySelector('.on')?.scrollIntoView({ block: 'nearest' }); }, [panel.index, rows]);
  return html`<div class="cm-slash pop cm-pick" role="listbox" aria-label=${t(TITLES[panel.kind])} aria-busy=${String(panel.busy)}>
    <div class="cm-pick-h">
      <button type="button" class="icon-btn" aria-label=${t('agents.approval.back')} onMouseDown=${e => e.preventDefault()} onClick=${onBack}><${Icon} n="left" /></button>
      <span class="mono">${panel.text}</span><b>${t(TITLES[panel.kind])}</b>
      ${panel.busy && html`<span class="spinner"></span>`}
    </div>
    <div class="cm-pick-list" ref=${list}>${rows === null ? html`<span class="cm-slash-none">${t('agents.ctl.loading')}</span>`
      : rows.map((r, i) => html`<button type="button" role="option" key=${r.value} aria-selected=${String(i === panel.index)} disabled=${panel.busy || blocked}
          class=${cls('item cm-slash-i cm-pick-i', i === panel.index && 'on')} onMouseDown=${e => e.preventDefault()} onMouseEnter=${() => onHover(i)} onClick=${() => onPick(r)}>
          <span class="cm-pick-n">${r.label}</span>
          <span class="cm-slash-d trunc">${r.note || ''}</span>
          ${r.on && html`<${Icon} n="check" class="cm-pick-on" />`}
        </button>`)}</div>
    ${panel.kind === 'model' && efforts.length > 0 && html`<div class="cm-pick-effort">
      <span>${t('agents.ctl.effort')}</span>
      <div class="cv-seg" role="radiogroup" aria-label=${t('agents.ctl.effort')}>
        ${efforts.map(v => html`<button type="button" key=${v} role="radio" aria-checked=${String(v === panel.effort)} class=${cls(v === panel.effort && 'on')}
          onMouseDown=${e => e.preventDefault()} onClick=${() => onEffort(v)}>${effortName(v)}</button>`)}
      </div>
    </div>`}
    <p class=${cls('cm-pick-k', !blocked && 'keys')}>${blocked ? t('agents.ctl.after_turn') : t(panel.kind === 'model' ? 'agents.slash.keys_model' : 'agents.slash.keys_pick')}</p>
  </div>`;
}
