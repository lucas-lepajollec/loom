// Réglages d'un agent depuis le champ de saisie : modèle, effort de
// réflexion et mode de permission. Le moteur les lit en bas de l'écran du
// CLI et les change en pilotant ses propres menus, pour cette session
// seulement (agentengine/controls.go). Claude, Codex et Antigravity.
import { t } from '../../core/i18n.js';
import { html, useState, cls } from '../../core/lib.js';
import { Icon } from '../../ui/icons.js';
import { Menu } from '../../ui/controls.js';
import { toast } from '../../ui/dialog.js';
import { api } from './client.js';
import { cliOf } from './store.js';

const CONTROL_MODES = new Set(['claude', 'codex', 'antigravity']);
export const supportsControls = session => cliOf(session.mode).controls ?? (CONTROL_MODES.has(session.mode) || !!session.controls?.pickers?.length);
const EFFORT_KEYS = { default: 'agents.cfg.cli_default', off: 'agents.ctl.effort_off', minimal: 'agents.ctl.effort_minimal', low: 'agents.admin.low', medium: 'agents.admin.medium', high: 'agents.admin.high', xhigh: 'agents.admin.xhigh', max: 'agents.admin.max' };
const effortLabel = e => EFFORT_KEYS[e] ? t(EFFORT_KEYS[e]) : e;
const MODE_KEYS = {
  build: ['agents.ctl.mode.build', 'agents.ctl.mode_hint.build'],
  default: ['agents.ctl.mode.default', 'agents.ctl.mode_hint.default'],
  acceptEdits: ['agents.ctl.mode.acceptEdits', 'agents.ctl.mode_hint.acceptEdits'],
  plan: ['agents.ctl.mode.plan', 'agents.ctl.mode_hint.plan'],
  auto: ['agents.ctl.mode.auto', 'agents.ctl.mode_hint.auto'],
  bypass: ['agents.ctl.mode.bypass', 'agents.ctl.mode_hint.bypass'],
};
const modeLabel = m => MODE_KEYS[m] ? t(MODE_KEYS[m][0]) : m;
const modeHint = m => MODE_KEYS[m] ? t(MODE_KEYS[m][1]) : '';

// État partagé par les puces du champ et le panneau Session : menu ouvert,
// liste des modèles lue dans le CLI, réglage en cours d'application.
// Liste des modèles par CLI, lue une fois par chargement de page.
const modelCache = new Map();
export const friendly = e => e?.code === 'CONFLICT' ? t('agents.ctl.busy') : e?.message;

// Modèles proposés par le /model du CLI de la session (lus une fois par page).
export async function loadModels(session) {
  if (modelCache.has(session.mode)) return modelCache.get(session.mode);
  const list = (await api.models(session.id))?.models || [];
  if (list.length) modelCache.set(session.mode, list);
  return list;
}
// Le modèle de la liste qui correspond à celui en bas de l'écran du CLI.
export const isCurrentModel = (m, model) => !!model && m.label.toLowerCase().includes(String(model).toLowerCase().replace(/^claude\s+/, ''));

export function useControls(session) {
  const [menu, setMenu] = useState(null);
  const [busy, setBusy] = useState('');
  const [models, setModels] = useState(() => modelCache.get(session.mode) || null);
  const c = session.controls || {};
  const native = c.pickers || [];
  const model = native.length ? c.model || session.displayModel?.model : session.displayModel?.model || c.model;
  const modeTitle = native.includes('mode') ? t('agents.ctl.agent') : t('agents.ctl.mode_label');
  const apply = async (key, value) => {
    setBusy(key);
    try { await api.controls(session.id, { [key]: value }); }
    catch (e) { toast(friendly(e), 'err'); }
    finally { setBusy(''); }
  };
  const open = async (kind, anchor) => {
    if (menu) { setMenu(null); return; }
    setMenu({ kind, anchor });
    if (!native.length && (kind === 'model' || kind === 'all') && !models) {
      try { setModels(await loadModels(session)); }
      catch (e) { toast(friendly(e), 'err'); if (kind === 'model') setMenu(null); else setModels([]); }
    }
  };
  const modeItems = () => (c.modes || []).map(m => ({ label: modeLabel(m), note: modeHint(m), selected: c.mode === m, run: () => apply('mode', m) }));
  const effortItems = () => (c.efforts || []).map(e => ({ label: effortLabel(e), selected: c.effort === e, run: () => apply('effort', e) }));
  const modelItems = () => models === null ? [{ label: t('agents.ctl.loading'), disabled: true, run: () => {} }]
    : models.map(m => ({ label: m.label, note: m.hint, selected: isCurrentModel(m, model), run: () => apply('model', m.label) }));
  // Sur téléphone, un seul bouton : modèle, effort et mode en trois groupes.
  const grouped = (group, list) => list.map((it, i) => ({ ...it, group, key: group + i }));
  // Le menu du modèle porte aussi l'effort de réflexion, en deux groupes.
  const nativeItems = [
    { key: 'model', label: t('agents.ctl.model'), note: model },
    { key: 'effort', label: t('agents.ctl.effort'), note: c.effort && effortLabel(c.effort) },
    { key: 'mode', label: modeTitle, note: c.mode && modeLabel(c.mode) },
  ].filter(it => native.includes(it.key) && (menu?.kind === 'all' || menu?.kind === it.key || (menu?.kind === 'model' && it.key === 'effort')))
    .map(it => ({ ...it, run: () => { setMenu(null); apply('picker', it.key); } }));
  const items = !menu ? [] : native.length ? nativeItems : menu.kind === 'all'
    ? [...grouped(t('agents.ctl.model'), modelItems()), ...grouped(t('agents.ctl.effort'), effortItems()), ...grouped(t('agents.ctl.mode_label'), modeItems())]
    : menu.kind === 'mode' ? modeItems() : menu.kind === 'effort' ? effortItems()
      : c.efforts?.length ? [...grouped(t('agents.ctl.model'), modelItems()), ...grouped(t('agents.ctl.effort'), effortItems())] : modelItems();
  const view = menu && html`<${Menu} anchor=${menu.anchor} place="above" onClose=${() => setMenu(null)} items=${items}
    label=${menu.kind === 'model' ? t('agents.ctl.model') : menu.kind === 'effort' ? t('agents.ctl.effort') : menu.kind === 'all' ? t('agents.ctl.settings') : modeTitle} />`;
  return { c, model, menu, busy, open, view, modeTitle, available: supportsControls(session) && !!session.pid };
}

export const effortName = effortLabel;
export const modeName = modeLabel;
export const modeNote = modeHint;

// waiting : une demande attend à l'écran du CLI (les touches iraient dans
// son dialogue) ; working : le modèle ne change qu'entre deux tours.
// part : 'mode' (accords et liberté de l'agent) ou 'model' (modèle et
// réflexion) ; sur téléphone, un seul bouton regroupe tout.
export function ControlsBar({ session, phone, disabled, waiting, working, part }) {
  const ctl = useControls(session);
  const { c, model, menu, busy } = ctl;
  if (!ctl.available) return null;
  const chip = (kind, text, title, icon) => {
    const off = disabled || !!busy || waiting || (working && (c.pickers?.length || (kind !== 'mode' && kind !== 'all')));
    const why = waiting ? t('agents.ctl.busy') : working && kind !== 'mode' ? t('agents.ctl.after_turn') : title;
    return html`<button type="button" class=${cls('cv-ctl', menu?.kind === kind && 'on')} disabled=${off}
      aria-haspopup="menu" aria-expanded=${String(menu?.kind === kind)} title=${why} aria-label=${title + (text ? ' : ' + text : '')}
      onClick=${e => ctl.open(kind, e.currentTarget)}>
      ${icon && html`<${Icon} n=${icon} />`}${text && html`<span class="trunc">${text}</span>`}
      ${busy === kind || (kind === 'all' && busy) || (kind === 'model' && busy === 'effort') ? html`<span class="spinner"></span>` : html`<${Icon} n="chevron" class="cv-ctl-caret" />`}</button>`;
  };
  if (phone) return html`<div class="cv-ctls">
    ${chip('all', c.effort ? effortLabel(c.effort) : '', t('agents.ctl.settings'), 'sliders')}
    ${ctl.view}
  </div>`;
  if (part === 'mode') return c.modes?.length > 0 || c.pickers?.includes('mode') ? html`<div class="cv-ctls">
    ${chip('mode', c.mode ? modeLabel(c.mode) : ctl.modeTitle, ctl.modeTitle)}
    ${ctl.view}
  </div>` : null;
  return html`<div class="cv-ctls">
    ${chip('model', model || t('agents.ctl.model'), c.efforts?.length || c.pickers?.includes('effort') ? t('agents.ctl.model_effort') : t('agents.ctl.model'))}
    ${ctl.view}
  </div>`;
}
