// Menu ouvert par une commande / : la carte reproduit l'écran interactif du
// CLI et le suit en direct (curseur, niveau suivant, curseur d'effort,
// recherche). Toucher une option la choisit ; au clavier, les flèches,
// Entrée et Échap vont au CLI comme dans le terminal.
import { t } from '../../core/i18n.js';
import { html, useEffect, useRef, useState, cls } from '../../core/lib.js';
import { Icon } from '../../ui/icons.js';
import { toast } from '../../ui/dialog.js';
import { cliOf, updateApproval } from './store.js';
import { answerApproval } from './actions.js';
import { api } from './client.js';

const EFFORT_KEYS = { minimal: 'agents.ctl.effort_minimal', low: 'agents.admin.low', medium: 'agents.admin.medium', high: 'agents.admin.high', xhigh: 'agents.admin.xhigh', max: 'agents.admin.max', ultra: 'agents.ctl.effort_ultra' };
const effortLabel = v => EFFORT_KEYS[v] ? t(EFFORT_KEYS[v]) : v;
const ARROWS = { ArrowUp: 'Up', ArrowDown: 'Down', ArrowLeft: 'Left', ArrowRight: 'Right', Tab: 'Tab', PageUp: 'PageUp', PageDown: 'PageDown', Home: 'Home', End: 'End' };

export function MenuCard({ item, session, first }) {
  const cli = cliOf(session?.mode).label;
  const [sessionOnly, setSessionOnly] = useState(true);
  const [busy, setBusy] = useState(false);
  const [query, setQuery] = useState(item.search ?? '');
  const box = useRef();
  const queue = useRef(Promise.resolve());
  // Les touches partent dans l'ordre, une requête après l'autre.
  const send = (keys, text = '') => {
    queue.current = queue.current.then(async () => {
      try { const r = await api.menuKeys(item.id, keys, text); if (r?.approval) updateApproval(r.approval); }
      catch (e) { if (e.code !== 'NOT_FOUND') toast(e.message, 'err'); }
    });
    return queue.current;
  };
  const scope = item.sessionScope && sessionOnly ? 'session' : '';
  const pick = async o => {
    setBusy(true);
    try { await answerApproval(item, { action: 'option', option: o.n, scope }); }
    catch (e) { toast(e.code === 'CONFLICT' ? t('agents.approval.gone') : e.message, 'err'); }
    finally { setBusy(false); }
  };
  const confirm = () => send([scope ? 's' : 'Enter']);
  // Un écran avec un réglage ←/→ (modèle + effort) : toucher une option la
  // surligne, « Valider » l'applique avec l'effort choisi.
  const moveOnly = !!item.slider && Number.isInteger(item.cursor);
  const moveTo = i => { const d = i - item.cursor; if (d) send(Array(Math.abs(d)).fill(d > 0 ? 'Down' : 'Up')); };
  const back = () => send(['Escape']);
  useEffect(() => { if (item.search !== undefined && item.search !== null && document.activeElement?.dataset?.menuSearch !== '1') setQuery(item.search); }, [item.search]);
  // Sur ordinateur, le menu prend le clavier dès qu'il s'ouvre, comme dans le terminal.
  useEffect(() => {
    if (!first || matchMedia('(hover: none)').matches) return;
    const a = document.activeElement;
    if (!a || a === document.body || a.closest?.('.cv-comp')) box.current?.focus({ preventScroll: true });
  }, [item.id]);
  const onKey = e => {
    if (e.target.dataset?.menuSearch === '1' && !['ArrowUp', 'ArrowDown', 'Enter', 'Escape'].includes(e.key)) return;
    if (ARROWS[e.key]) { e.preventDefault(); send([e.shiftKey && e.key === 'Tab' ? 'BTab' : ARROWS[e.key]]); return; }
    if (e.key === 'Enter') { e.preventDefault(); confirm(); return; }
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); back(); return; }
    const n = Number.parseInt(e.key, 10);
    const o = n >= 1 && item.options?.find(x => x.n === n);
    if (o && !e.metaKey && !e.ctrlKey && !e.altKey) { e.preventDefault(); pick(o); }
  };
  const onSearch = value => {
    const prev = query;
    setQuery(value);
    let common = 0;
    while (common < prev.length && common < value.length && prev[common] === value[common]) common++;
    const erase = Array(prev.length - common).fill('BSpace');
    send(erase, value.slice(common));
  };
  const options = item.options || [];
  const slider = item.slider;
  const sliderIndex = slider ? slider.values.indexOf(slider.current) : -1;
  const setLevel = v => {
    const delta = slider.values.indexOf(v) - sliderIndex;
    if (!delta || sliderIndex < 0) return;
    send(Array(Math.abs(delta)).fill(delta > 0 ? 'Right' : 'Left'));
  };
  return html`<div class="cv-tray cv-menu anim-rise" role="group" aria-label=${item.message || t('agents.tray.menu', { cli })} tabIndex="0" ref=${box} onKeyDown=${onKey}>
    <div class="cv-tray-h"><${Icon} n="menu" /><div><span class="cv-tray-kicker">${t('agents.tray.menu', { cli })}</span><b>${item.message || item.toolSummary || t('agents.tray.menu', { cli })}</b></div></div>
    ${item.search !== undefined && item.search !== null && html`<label class="cv-menu-search"><${Icon} n="search" />
      <input type="search" data-menu-search="1" value=${query} placeholder=${t('agents.menu.search')} aria-label=${t('agents.menu.search')} onInput=${e => onSearch(e.currentTarget.value)} /></label>`}
    ${item.tabs?.labels?.length > 1 && html`<div class="cv-seg cv-menu-tabs" role="tablist">
      ${item.tabs.labels.map((label, i) => html`<button type="button" key=${label} role="tab" aria-selected=${String(i === item.tabs.current)} class=${cls(i === item.tabs.current && 'on')}
        onClick=${() => { const d = i - item.tabs.current; if (d) send(Array(Math.abs(d)).fill(d > 0 ? 'Right' : 'Left')); }}>${label}</button>`)}
    </div>`}
    ${options.length > 0 && html`<div class=${cls('cv-acts vertical cv-menu-list', options.length > 6 && 'many')} role="listbox" aria-label=${item.message || ''}>
      ${item.more?.[0] > 0 && html`<button type="button" class="cv-menu-more" onClick=${() => send(Array((item.cursor ?? 0) + 1).fill('Up'))}><${Icon} n="chevron" class="up" />${t('agents.menu.more', { n: item.more[0] })}</button>`}
      ${options.map((o, i) => html`<button type="button" key=${o.n} role="option" aria-selected=${String(item.cursor === i)} disabled=${busy}
          class=${cls('cv-choice', item.cursor === i && 'cursor', o.multi && o.checked && 'on')} onClick=${() => moveOnly ? moveTo(i) : pick(o)}>
        ${o.multi && html`<span class=${cls('cv-box', o.checked && 'on')} aria-hidden="true">${o.checked && html`<${Icon} n="check" />`}</span>`}
        <span class="cv-choice-t"><span>${o.label}</span>${o.hint && html`<small>${o.hint}</small>`}</span>
        ${item.cursor === i ? html`<${Icon} n="right" class="cv-menu-cur" />` : o.n <= 9 && html`<kbd aria-hidden="true">${o.n}</kbd>`}</button>`)}
      ${item.more?.[1] > 0 && html`<button type="button" class="cv-menu-more" onClick=${() => send(Array(options.length - (item.cursor ?? 0)).fill('Down'))}><${Icon} n="chevron" />${t('agents.menu.more', { n: item.more[1] })}</button>`}
    </div>`}
    ${slider && sliderIndex >= 0 && html`<div class="cv-menu-slider">
      <span class="cv-menu-slider-l">${t('agents.ctl.effort')}</span>
      <div class="cv-seg" role="radiogroup" aria-label=${t('agents.ctl.effort')}>
        ${slider.values.map(v => html`<button type="button" key=${v} role="radio" aria-checked=${String(v === slider.current)} class=${cls(v === slider.current && 'on')} onClick=${() => setLevel(v)}>${effortLabel(v)}</button>`)}
      </div>
    </div>`}
    <div class="cv-tray-nav">
      <button type="button" class="cv-choice quiet" onClick=${back}><${Icon} n="left" />${t('agents.approval.back')}</button>
      ${item.sessionScope && html`<label class="cv-tray-scope"><input type="checkbox" checked=${sessionOnly} onChange=${e => setSessionOnly(e.currentTarget.checked)} /><span>${t('agents.approval.session_only')}</span></label>`}
      <span class="grow"></span>
      ${(!options.length || moveOnly) && html`<button type="button" class="cv-choice primary" onClick=${confirm}>${t('agents.menu.apply')}</button>`}
    </div>
    <p class="cv-menu-hint">${t('agents.menu.keys_hint')}</p>
  </div>`;
}
