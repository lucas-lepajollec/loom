import { t, getLang } from '../../core/i18n.js';
// Sélecteur de modèle d'une discussion : une recherche, un filtre (tous,
// local, cloud), puis les modèles groupés par moteur (llama.cpp, chaque moteur
// lié) et par fournisseur cloud. Choisir un modèle d'un autre moteur bascule
// Loom sur ce moteur ; la discussion reste la même quel que soit le choix.
import { Logo } from '../../ui/logo.js';
import { html, useState, useStore, useMemo, cls, fmtBytes, baseName } from '../../core/lib.js';
import { Icon } from '../../ui/icons.js';
import { DropdownButton, Seg, Popover } from '../../ui/controls.js';
import { app, go, refreshLibrary, refreshWorkspace, runtimeKind } from '../../core/state.js';
import { chat, chooseLocal, chooseRemote } from './engine.js';
import { executionKey } from './execution.js';
import { backToLlama, kindLabel, linkedEngineActive, loadLinks, useLink } from '../engines/inventory.js';

// Regroupe les variantes natives (-low/-medium/-high) sous un seul modèle.


export function currentExec() {
  const c = chat.get(), s = c.session;
  if (c.mode === 'thread' && s) {
    const kind = runtimeKind(s.runtime_id);
    // Retired runtime IDs remain display-only; live selection uses Local/Cloud.
    const model = baseName(s.model).replace(/-(low|medium|high|xhigh)$/, '').replace(/^[\w.-]+:(?=.)/, '').replace(/\.gguf$/i, '');
    return model && model !== 'default' ? { kind, name: model, sub: s.provider_name } : { kind, name: s.provider_name || s.runtime_id, sub: t("chat.picker.modele_par_defaut") };
  }
  if (c.localTarget) return { kind: 'local', name: c.localTarget.name || baseName(c.localTarget.model || '').replace(/\.gguf$/i, ''), sub: c.localTarget.presetIndex ? 'preset' : '' };
  const st = app.get().status;
  if (st && st.model) return { kind: 'local', name: st.preset_name || baseName(st.model_name || st.model).replace(/\.gguf$/i, ''), sub: st.preset_name ? 'preset' : '' };
  return { kind: 'local', name: '', sub: '' };
}

// Éditeur du modèle, déduit de son identifiant (« anthropic/claude… », « gemini-3… »).
const VENDORS = () => ([[/^loom:/, t("chat.picker.modeles_loom_local")], [/claude|anthropic|^(opus|sonnet|haiku|fable)/, 'Anthropic'], [/gemini|gemma|google/, 'Google'], [/(^|\/)(gpt|o\d|codex|openai)/, 'OpenAI'], [/deepseek/, 'DeepSeek'],
  [/qwen|alibaba/, 'Qwen'], [/glm|z-ai|zhipu/, 'Zhipu · GLM'], [/kimi|moonshot/, 'Moonshot · Kimi'], [/minimax/, 'MiniMax'], [/grok|x-ai|xai/, 'xAI'],
  [/mistral|codestral|magistral|devstral/, 'Mistral'], [/llama|meta/, 'Meta'], [/nemotron|nvidia/, 'NVIDIA'], [/cohere|command/, 'Cohere']]);
export const vendorOf = id => { const s = String(id).toLowerCase(); const v = VENDORS().find(([re]) => re.test(s)); return v ? v[1] : t("chat.picker.autres"); };

// Regroupe des lignes par fournisseur, puis par éditeur quand il y en a plusieurs.
function grouped(rows) {
  const groups = new Map();
  for (const r of rows) { if (!groups.has(r.group)) groups.set(r.group, []); groups.get(r.group).push(r); }
  return [...groups].map(([name, items]) => {
    const vendors = new Map();
    for (const r of items) { const v = r.via || vendorOf(r.vendorKey); if (!vendors.has(v)) vendors.set(v, []); vendors.get(v).push(r); }
    return { name, logo: items[0].logo, cli: items[0].cli, subs: vendors.size > 1 || (items[0].cli && vendors.size === 1 && !vendors.has(t("chat.picker.autres"))) ? [...vendors].sort((a, b) => a[0].localeCompare(b[0])) : [['', items]] };
  });
}

export const EXEC_TAG = { local: ['Local', 'blue'], cloud: ['Cloud', 'violet'], retired: ['Archive', 'amber'] };

function Row({ title, sub, right, active, loaded, nested, onPick }) {
  return html`<button type="button" class=${cls('item pick-row', active && 'active')} aria-pressed=${String(!!active)} onClick=${onPick}>
    ${!nested && html`<span class=${cls('dot', loaded ? 'green' : '')}></span>`}
    <span class="pick-txt"><b>${title}</b>${sub && html`<small>${sub}</small>`}</span>
    ${right && html`<span class="pick-right">${right}</span>`}
    ${active && html`<${Icon} n="check" class="item-check" />`}
  </button>`;
}

export function Picker({ phone, place, inline } = {}) {
  const [anchor, setAnchor] = useState(null);
  const { status, workspace, models, presets, unavailable } = useStore(app, s => ({ status: s.status, workspace: s.workspace, models: s.models, presets: s.presets, unavailable: s.unavailable }));
  const route = useStore(chat, executionKey);
  const pending = useStore(chat, s => s.localTarget);
  const cur = currentExec();
  const [tab, setTab] = useState('all');
  const [q, setQ] = useState('');
  const [links, setLinks] = useState([]);
  const node = useStore(app, s => s.engineNode);
  const open = e => {
    refreshLibrary(); refreshWorkspace();
    loadLinks(app.get().engineNode).then(r => setLinks(r.links)).catch(() => {});
    setTab('all'); setQ(''); setAnchor(e.currentTarget);
  };
  const close = () => setAnchor(null);
  const wsModels = (workspace && workspace.models) || [];
  const match = localT => !q || String(localT).toLowerCase().includes(q.toLowerCase());

  const lists = useMemo(() => {
    if (!anchor) return { local: [], cloud: [], engines: [] };
    const linked = linkedEngineActive(status) || !!node?.direct && !node.managed;
    const llamaStatus = linked ? null : status;
    const viaLlama = run => async () => { if (!linked || await backToLlama()) run(); };
    const switching = linked && t('chat.picker.switch_to', { engine: 'llama.cpp' });
    const visible = new Map(wsModels.filter(m => m.kind === 'local').flatMap(m => [[m.model, m.enabled], [m.engine_value || m.model, m.enabled]]));
    const weights = (models || []).filter(m => !m.remote && !/mmproj/i.test(m.name) && visible.get(m.path || m.value) !== false);
    const host = node && !node.direct ? node.hostname : app.get().serverInfo?.hostname || t('app.shell.cette_machine');
    const llama = [
      ...(presets || []).map((p, i) => ({ id: 'p' + p.id, preset: true, title: p.name || p.id, sub: switching || (p.model ? baseName(p.model).replace(/\.gguf$/i, '') : ''), active: cur.kind === 'local' && (pending ? pending.presetIndex === i + 1 : llamaStatus && llamaStatus.preset_id === p.id), loaded: llamaStatus && llamaStatus.preset_id === p.id && llamaStatus.health, run: viaLlama(() => chooseLocal({ presetIndex: i + 1, name: p.name, model: p.model })) })),
      ...weights.map(m => ({ id: 'm' + m.path, title: m.name.replace(/\.gguf$/i, ''), sub: switching || [quantOf(m.name), fmtBytes(m.size), m.shards > 1 ? m.shards + t("chat.picker.fichiers") : '', llamaStatus && llamaStatus.health && (llamaStatus.model === m.path || llamaStatus.model === (m.value || m.path)) ? t('chat.picker.loaded') : ''].filter(Boolean).join(' · '), active: cur.kind === 'local' && (pending ? !pending.presetIndex && (pending.model === (m.value || m.path) || pending.path === m.path) : llamaStatus && (llamaStatus.model === m.path || llamaStatus.model === (m.value || m.path)) && !llamaStatus.preset_id), loaded: llamaStatus && llamaStatus.health && (llamaStatus.model === m.path || llamaStatus.model === (m.value || m.path)), run: viaLlama(() => chooseLocal({ path: m.path, model: m.value || m.path, name: m.name })) })),
    ];
    // Chaque moteur lié avec ses modèles : tous ceux qu'il sert quand il est
    // actif, sinon celui qu'il servait la dernière fois.
    const served = (models || []).filter(m => m.remote);
    const engines = [{ id: 'llama', title: t('engines.model_on', { engine: 'llama.cpp', host }), rows: llama },
      ...links.map(link => {
        const names = link.active && served.length ? served.map(m => m.value) : [link.served_model || link.model].filter(Boolean);
        return { id: link.id, title: t('engines.model_on', { engine: link.name, host: link.host }), rows: names.map(model => {
          const name = baseName(model).replace(/\.gguf$/i, '');
          const on = link.active && status && status.model === model;
          return { id: 'l' + link.id + '/' + model, title: name, sub: link.active ? kindLabel(link.kind) : t('chat.picker.switch_to', { engine: link.name }),
            active: cur.kind === 'local' && !pending && on, loaded: on && status.health,
            run: link.active ? () => chooseLocal({ model, name }) : async () => { if (await useLink(link, model)) chooseLocal({ model, name }); } };
        }) };
      })];
    const local = engines.flatMap(e => e.rows);
    const cloud = wsModels.filter(m => m.kind === 'cloud' && m.enabled).map(m => ({ id: m.id, title: m.name, sub: '', group: m.provider_name, vendorKey: m.model, active: cur.kind === 'cloud' && chat.get().session && chat.get().session.provider_id === m.provider_id && chat.get().session.model === m.model, run: () => chooseRemote(m) }));
    return { local, cloud, engines };
  }, [anchor, status, workspace, models, presets, pending, route, cur.kind, cur.name, links, node, getLang()]);

  const pick = list => list.filter(r => match(r.title + ' ' + r.sub + ' ' + (r.group || '')));
  const shownLocal = tab === 'cloud' ? [] : pick(lists.local), shownCloud = tab === 'local' ? [] : pick(lists.cloud);
  const shown = [...shownLocal, ...shownCloud];
  const [tag] = EXEC_TAG[cur.kind];
  const emptyText = tab === 'cloud' ? t("chat.picker.aucun_modele_cloud_ajoute_un_fournisseur_dans_cloud") : t("chat.picker.aucun_modele_local_telecharge_un_gguf_depuis_le_hub");
  const rowsOf = list => list.map(r => html`<${Row} key=${r.id} ...${r} onPick=${() => { close(); r.run(); }} />`);
  const shownIds = new Set(shownLocal.map(r => r.id));
  const engineGroups = lists.engines.map(e => ({ ...e, rows: e.rows.filter(r => shownIds.has(r.id)) })).filter(e => e.rows.length);

  const extra = cur.kind === 'local' ? (linkedEngineActive(status) ? kindLabel(status.engine_kind) : quantOf(status && (status.model_name || status.model))) : cur.sub;
  const trigger = inline
    ? html`<button type="button" class=${cls('cv-ctl exec-ctl exec-btn', anchor && 'on')} aria-haspopup="dialog" aria-expanded=${String(!!anchor)} title=${cur.name ? [cur.name, tag, extra].filter(Boolean).join(' · ') : t('chat.picker.choisir_un_modele')} onClick=${open}>
        <span class="trunc">${cur.name || t("chat.picker.choisir_un_modele")}</span>
        ${cur.name && extra && html`<small class="exec-ctl-sub">${extra}</small>`}
        <${Icon} n="chevron" class="cv-ctl-caret" />
      </button>`
    : html`<${DropdownButton} class="exec-btn" popup="dialog" open=${anchor} onClick=${open}>
        ${cur.name ? html`<${Icon} n=${cur.kind === 'cloud' ? 'cloud' : 'chip'} class="exec-ico" /><b>${cur.name}</b><span class="exec-sub"><span class="exec-route">${tag}</span>${extra ? ' · ' + extra : ''}</span>` : html`<${Icon} n="chip" class="exec-ico" /><b>${t("chat.picker.choisir_un_modele")}</b>`}
      </${DropdownButton}>`;
  return html`${trigger}
    ${anchor && html`<${Popover} sheet anchor=${anchor} place=${place} onClose=${close} label=${t('chat.picker.choisir_un_modele')} width=${468} heightLimit=${560} heightRatio=${0.76} class="picker">
      <div class="pick-top">
        <label class="search pick-q"><${Icon} n="search" /><input autofocus=${!phone} aria-label=${t('mobile.search_models')} placeholder="${t("chat.picker.rechercher_un_modele_un_preset_un_harness")}" value=${q} onInput=${e => setQ(e.target.value)} /></label>
        <${Seg} value=${tab} size="sm" onChange=${setTab} label="${t("chat.picker.type_d_execution")}" options=${[
          { value: 'all', label: t('chat.picker.all') },
          { value: 'local', label: t("chat.picker.local"), count: lists.local.length },
          { value: 'cloud', label: t("chat.picker.cloud"), count: lists.cloud.length }]} />
      </div>
      <div class="pick-list" key=${tab}>
        ${(tab !== 'cloud' && (unavailable.models || unavailable.presets) || tab !== 'local' && unavailable.workspace) && html`<div class="alert amber" role="status">${t('access.unavailable')}</div>`}
        ${!shown.length ? html`<div class="pick-empty">${q ? t("chat.picker.aucun_resultat_pour") + q + ' ».' : emptyText}</div>` : html`
          ${engineGroups.map(e => html`<div class="pick-g" key=${e.id}><div class="pick-h">${e.title}</div>${rowsOf(e.rows)}</div>`)}
          ${grouped(shownCloud).map(g => html`<div class="pick-g" key=${g.name}>
              <div class="pick-h"><span>${t('chat.picker.cloud')} · ${g.name}</span></div>
              ${g.subs.map(([v, items]) => html`${v && html`<div class="pick-sub"><${Logo} name=${v} size="xs" />${v}</div>`}${items.map(r => html`<${Row} key=${r.id} ...${r} nested onPick=${() => { close(); r.run(); }} />`)}`)}
            </div>`)}`}
      </div>
      <div class="pick-foot">
        <button class="btn sm" type="button" onClick=${() => { close(); app.set({ newPreset: true }); go('local'); }}>${t("chat.picker.nouveau_preset")}</button>
        <button class="btn sm" type="button" onClick=${() => { close(); go(tab === 'cloud' ? 'cloud' : 'local'); }}>${t('chat.picker.manage_models')}</button></div>
    </${Popover}>`}`;
}

// Quantisation lisible d'un fichier GGUF (« Q4_K_M »).
function quantOf(name) { const m = /(?:^|[-_.])((?:I?Q\d[\w]*?)|F16|BF16|F32)(?:\.gguf)?$/i.exec(String(name || '').replace(/\.gguf$/i, '')); return m ? m[1].toUpperCase() : ''; }
