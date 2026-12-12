// Cloud : fournisseurs d'API centralisés dans Loom (style natif original),
// avec synchronisation vers les agents (Hermes, T3 Code, terminaux).
import { t } from '../../core/i18n.js';
import { Logo } from '../../ui/logo.js';
import { SectionTabs } from '../../app/sections.js';
import { html, useState, useEffect, cls } from '../../core/lib.js';
import { Drawer } from '../../ui/drawer.js';
import { Icon } from '../../ui/icons.js';
import { Empty, Seg, Tip } from '../../ui/controls.js';
import { Modal, confirm, toast } from '../../ui/dialog.js';
import { copyText } from '../../ui/clipboard.js';
import { get, post } from '../../core/api.js';
import { GROUPS, ALL, entryFor } from './catalog.js';

function Connect({ provider, entry, onClose, onSaved }) {
  const editing = !!provider;
  const [step, setStep] = useState(editing || entry ? 1 : 0);
  const [preset, setPreset] = useState(entry || null);
  const [name, setName] = useState(provider ? provider.name : entry && !entry.custom ? entry.name : '');
  const [endpoint, setEndpoint] = useState(provider ? provider.endpoint : entry ? entry.endpoint : '');
  const [key, setKey] = useState('');
  const [usage, setUsage] = useState(provider ? provider.usage_mode !== 'none' : entry ? !!entry.usage : true);
  const nokey = !!(preset && preset.nokey);
  const [remember, setRemember] = useState(provider ? !!provider.remember : true);
  const [catalog, setCatalog] = useState(provider ? provider.models || [] : []);
  const [sel, setSel] = useState(new Set(provider ? provider.models || [] : []));
  const [q, setQ] = useState('');
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState('');
  const pick = p => { setPreset(p); setName(p.custom ? '' : p.name); setEndpoint(p.endpoint); setUsage(!!p.usage); setStep(1); };
  const detect = async () => {
    if (!endpoint || (!key && !nokey && !(provider && provider.ready))) { setMsg(t('cloud.page.renseigne_la_cle') + (!endpoint ? t('cloud.page.et_l_url') : '') + '.'); return; }
    setBusy(true); setMsg(t('cloud.page.lecture_du_catalogue'));
    const r = await post('/api/providers/models', { id: provider ? provider.id : '', endpoint, key: key || (nokey ? 'local' : ''), consent: true }).catch(e => ({ ok: false, error: e.message }));
    setBusy(false);
    if (!r.ok) { setMsg(r.error || t('cloud.page.catalogue_indisponible')); return; }
    const detected = r.models || [];
    setCatalog([...new Set([...detected, ...sel])]); setStep(2); setMsg(t('models.cloud.detected', { n: detected.length }));
  };
  const save = async () => {
    const models = [...sel];
    if (!models.length || models.length > 32) { setMsg(t('cloud.page.choisis_entre_1_et_32_modeles')); return; }
    setBusy(true);
    const r = await post('/api/providers/save', { id: provider ? provider.id : '', name: name || (preset && preset.name) || t('cloud.page.fournisseur'), endpoint, model: models[0], models, key: key || (nokey && !editing ? 'local' : ''), usage_mode: usage ? '' : 'none', remember: !nokey && remember }).catch(e => ({ ok: false, error: e.message }));
    setBusy(false);
    if (!r.ok) { setMsg(r.error); return; }
    toast(r.warning || t('cloud.page.fournisseur_enregistre'), r.warning ? 'err' : undefined);
    onSaved();
    onClose();
  };
  const list = catalog.filter(m => !q || m.toLowerCase().includes(q.toLowerCase()));
  return html`<${Modal} wide title=${editing ? t('cloud.page.modeles_de') + provider.name : t('cloud.page.connecter_un_fournisseur')} sub=${step === 0 ? t('cloud.page.choisis_un_fournisseur_compatible_chat_completions') : step === 1 ? t('cloud.page.la_cle_reste_en_memoire_cote_serveur_rien_n_est_ecrit_sur_le_disq') : t('cloud.page.choisis_les_modeles_proposes_dans_tes_discussions')} onClose=${onClose}
      foot=${step === 2 ? html`<span class="grow muted">${t('models.cloud.selected', { n: sel.size })}</span><button class="btn" onClick=${onClose}>${t('cloud.page.annuler')}</button><button class="btn primary" disabled=${busy} onClick=${save}>${t('cloud.page.enregistrer')}</button>`
        : step === 1 ? html`<button class="btn" onClick=${() => editing ? onClose() : setStep(0)}>${editing ? t('cloud.page.annuler') : t('chat.composer.retour')}</button><button class="btn primary" disabled=${busy} onClick=${detect}>${busy ? html`<span class="spinner"></span>` : ''}${t('cloud.page.detecter_les_modeles')}</button>` : ''}>
    ${step === 0 && html`<div class="preset-grid">${ALL.map(p => html`<button class="btn preset-card" onClick=${() => pick(p)}><b>${p.name}</b><span>${p.hint}</span></button>`)}</div>`}
    ${step === 1 && html`
      ${!editing && html`<label class="field"><span>${t('cloud.page.nom')}</span><input class="input" value=${name} onInput=${e => setName(e.target.value)} placeholder=${t('cloud.page.ex_openrouter')} /></label>`}
      <label class="field"><span>${t('cloud.page.url_de_base')}</span><input class="input mono" value=${endpoint} readonly=${editing} onInput=${e => setEndpoint(e.target.value)} placeholder="https://api.example.com/v1" /></label>
      <label class="field"><span>${t('cloud.page.cle_api')}</span><input class="input" type="password" autocomplete="off" value=${key} onInput=${e => setKey(e.target.value)} placeholder=${provider && provider.ready ? t('cloud.page.deja_en_memoire_laisser_vide_pour_la_garder') : nokey ? t('cloud.page.facultative_pour_un_serveur_local') : 'sk-…'} /></label>
      ${!nokey && html`<label class="check"><input type="checkbox" checked=${remember} onChange=${e => setRemember(e.target.checked)} /><span>${t('cloud.page.memoriser_la_cle_dans_le_trousseau_du_systeme')}<${Tip} text=${t('cloud.page.gardee_par_windows_macos_ou_le_trousseau_linux_jamais_dans_les_fi')} /></span></label>`}
      <label class="check"><input type="checkbox" checked=${usage} onChange=${e => setUsage(e.target.checked)} /><span>${t('cloud.page.demander_le_decompte_des_tokens')}<${Tip} text=${t('cloud.page.a_decocher_si_le_fournisseur_refuse_l_option_stream_options')} /></span></label>`}
    ${step === 2 && html`<label class="search"><${Icon} n="search" /><input aria-label=${t('cloud.page.filtrer_le_catalogue')} placeholder=${t('cloud.page.filtrer_le_catalogue')} value=${q} onInput=${e => setQ(e.target.value)} /></label>
      <div class="catalog">${list.map(m => html`<label class=${cls('choice', sel.has(m) && 'on')}><input type="checkbox" checked=${sel.has(m)} onChange=${e => { const n = new Set(sel); e.target.checked ? n.add(m) : n.delete(m); setSel(n); }} /><span class="grow"><b class="mono">${m}</b></span></label>`)}</div>`}
    ${msg && html`<p class="note">${msg}</p>`}
  </${Modal}>`;
}

function SyncDialog({ provider, targets, onClose }) {
  const [busy, setBusy] = useState(false);
  const [snippet, setSnippet] = useState('');
  const apply = async targetId => {
    setBusy(true);
    const r = await post('/api/cloud/sync/apply', { provider_id: provider.id, target: targetId }).catch(e => ({ ok: false, error: e.message }));
    setBusy(false);
    if (!r.ok) return toast(r.error || t('v2.cloud.sync_err'), 'err');
    if (r.snippet) setSnippet(r.snippet);
    else toast(r.message || t('v2.cloud.synced'));
  };
  return html`<${Modal} title=${t('v2.cloud.sync_title', { name: provider.name })} sub=${t('v2.cloud.sync_sub')} onClose=${onClose}
      foot=${html`<button type="button" class="btn primary" onClick=${onClose}>${t('v2.common.close')}</button>`}>
    <div class="card rows">
      ${(targets || []).map(tg => html`<div key=${tg.id} class="row">
        <div class="grow">
          <b>${tg.name}</b>
          <div class="muted">${tg.note}</div>
          ${tg.path && html`<div class="mono muted trunc">${tg.path}</div>`}
        </div>
        <button type="button" class="btn sm primary" disabled=${busy || (!tg.detected && tg.can_write)} onClick=${() => apply(tg.id)}>
          ${tg.can_write ? t('v2.cloud.sync_btn') : t('v2.cloud.generate_btn')}
        </button>
      </div>`)}
    </div>
    ${snippet && html`<div class="field" style="margin-top:12px">
      <div class="sec-h"><b>${t('v2.cloud.generated_cfg')}</b>
        <button type="button" class="btn sm" onClick=${async () => toast(await copyText(snippet) ? t('v2.common.copied') : t('v2.common.copy_denied'))}>${t('v2.common.copy')}</button>
      </div>
      <pre class="code mono">${snippet}</pre>
    </div>`}
  </${Modal}>`;
}

function ProviderRow({ e, p, onOpen, onConnect, onSync }) {
  const name = p?.name || e.name;
  const state = p ? p.ready ? t('models.cloud.connected') : t('cloud.page.a_reconnecter') : '';
  return html`<div class="models-row">
    ${e.custom ? html`<span class="logo-mark sm"><${Icon} n="plus" /></span>` : html`<${Logo} id=${e.logo} name=${e.name} />`}
    <div class="models-row-main">
      <b>${name}</b><small>${[e.hint, state].filter(Boolean).join(' · ')}</small>
    </div>
    ${p && html`<i class=${cls('dot', p.ready ? 'green' : 'amber')} aria-hidden="true"></i>`}
    ${p && p.ready && html`<button class="btn sm" onClick=${onSync}><${Icon} n="plug" />${t('v2.cloud.send_agents')}</button>`}
    ${p ? html`<button class="btn sm" onClick=${onOpen}>${p.ready ? t('cloud.page.gerer') : t('cloud.page.reconnecter')}</button>`
      : html`<button class="btn sm" onClick=${onConnect}>${t('cloud.page.connecter')}</button>`}
  </div>`;
}

function ProviderDetail({ p, onModels, onForget, onSync }) {
  const list = p.models || [];
  return html`<div class="insp-body">
    <div class="insp-model"><${Logo} id=${(entryFor(p) || {}).logo} name=${p.name} size="lg" /><div><b>${p.name}</b><span class="mono trunc">${p.endpoint}</span></div></div>
    <div class="card pad-sm">
      <div class="kv"><span>${t('cloud.page.cle_api')}</span><span class="state"><i class=${cls('dot', p.ready && 'green')}></i>${!p.ready ? t('cloud.page.a_reconnecter') : p.remember ? t('cloud.page.memorisee_dans_le_trousseau') : t('cloud.page.en_memoire_jusqu_au_redemarrage')}</span></div>
      <div class="kv"><span>${t('cloud.page.protocole')}</span><span>${t('cloud.page.chat_completions')}</span></div>
      ${p.model && html`<div class="kv"><span>${t('v2.cloud.default_model')}</span><span class="mono trunc">${p.model}</span></div>`}
    </div>
    <div class="sec-h" style="margin:4px 0 -4px"><h2>${t('cloud.page.modeles')}</h2><button class="btn sm" onClick=${onModels}>${p.ready ? t('cloud.page.choisir_les_modeles') : t('cloud.page.reconnecter')}</button></div>
    ${list.length > 0 && html`<div class="card rows">${list.map(m => html`<div key=${m} class="row"><span class="grow t mono">${m}</span></div>`)}</div>`}
    <div class="chips">
      ${p.ready && html`<button class="btn primary" onClick=${onSync}><${Icon} n="plug" />${t('v2.cloud.send_agents')}</button>`}
      <button class="btn" onClick=${onForget}><${Icon} n="key" />${t('cloud.page.oublier_la_cle')}</button>
    </div>
  </div>`;
}

export function CloudPage() {
  const [providers, setProviders] = useState(null);
  const [targets, setTargets] = useState([]);
  const [dlg, setDlg] = useState(null);
  const [open, setOpen] = useState(null);
  const [syncing, setSyncing] = useState(null);
  const [filter, setFilter] = useState('all');
  const [q, setQ] = useState('');

  const load = async () => {
    const [p, tg] = await Promise.all([
      get('/api/providers').catch(() => null),
      get('/api/cloud/sync/targets').catch(() => null),
    ]);
    setProviders(p?.ok ? (p.providers || []) : []);
    if (tg?.ok) setTargets(tg.targets || []);
  };
  useEffect(() => { load(); }, []);

  const forget = async p => {
    if (!await confirm(t('cloud.page.oublier_la_cle'), t('cloud.page.la_cle_de') + p.name + t('cloud.page.est_retiree_de_la_memoire_les_modeles_restent_listes'), { ok: t('cloud.page.oublier') })) return;
    const result = await post('/api/providers/disconnect', { id: p.id });
    if (!result.ok) return toast(result.error, 'err');
    load();
  };

  const list = providers || [];
  const byEntry = new Map(), custom = [];
  for (const p of list) { const e = entryFor(p); if (e && !byEntry.has(e)) byEntry.set(e, p); else custom.push(p); }
  const ready = list.filter(p => p.ready).length, warn = list.length - ready;
  const query = q.trim().toLowerCase();
  const match = (e, p) => [e.name, e.hint, p?.name, p?.endpoint].some(text => text?.toLowerCase().includes(query));
  const connected = [...byEntry, ...custom.map(p => [{ name: p.name, hint: String(p.endpoint || '').replace(/^https?:\/\//, '') }, p])]
    .filter(([e, p]) => match(e, p) && (filter === 'all' || (filter === 'on' ? p.ready : !p.ready)));
  const groups = filter === 'all' ? GROUPS.map(g => ({ name: g.name, items: g.items.filter(e => !byEntry.has(e) && match(e)) }))
    .filter(g => g.items.length) : [];
  const filters = [
    { value: 'all', label: t('cloud.page.tous') },
    { value: 'on', label: t('cloud.page.connectes'), count: ready },
    { value: 'warn', label: t('cloud.page.a_reconnecter'), count: warn },
  ];
  const opened = list.find(p => p.id === open);
  const row = (e, p) => html`<${ProviderRow} key=${p?.id || e.name} e=${e} p=${p} onOpen=${() => setOpen(p.id)} onConnect=${() => setDlg({ entry: e })} onSync=${() => setSyncing(p)} />`;
  const group = (name, rows) => html`<section class="models-group" key=${name}>
    <div class="models-section-head"><h2>${name}</h2></div><div class="models-card">${rows}</div>
  </section>`;
  const searchLabel = t('cloud.page.chercher_un_fournisseur');
  return html`<div class="view page models-page"><div class="page-in models-layout">
    <${SectionTabs} />
    <h1 class="sr">${t('cloud.page.cloud')}</h1>
    <div class="models-toolbar">
      <label class="search"><${Icon} n="search" /><input placeholder=${searchLabel} aria-label=${searchLabel} value=${q} onInput=${e => setQ(e.target.value)} /></label>
      <${Seg} size="sm" value=${filter} onChange=${setFilter} label=${t('models.cloud.filter')} options=${filters} />
      <${Tip} text=${t('v2.cloud.lead')} />
    </div>
    ${providers === null ? html`<div class="skeleton models-loading"></div>` : html`
      ${connected.length > 0 && group(t('models.cloud.saved'), connected.map(([e, p]) => row(e, p)))}
      ${groups.map(g => group(g.name, g.items.map(e => row(e, null))))}
      ${!connected.length && !groups.length && html`<div class="models-card"><${Empty} icon="search" title=${t('local.page.aucun_resultat')} text=${t('local.page.essaie_un_autre_filtre')} /></div>`}`}
    ${opened && html`<${Drawer} title=${opened.name} class="cx-drawer" onClose=${() => setOpen(null)}><${ProviderDetail} p=${opened} onModels=${() => setDlg({ provider: opened })} onForget=${() => forget(opened)} onSync=${() => setSyncing(opened)} /></${Drawer}>`}
    ${dlg && html`<${Connect} provider=${dlg.provider} entry=${dlg.entry} onClose=${() => setDlg(null)} onSaved=${load} />`}
    ${syncing && html`<${SyncDialog} provider=${syncing} targets=${targets} onClose=${() => setSyncing(null)} />`}
  </div></div>`;
}
