// Inventaire des moteurs : les builds llama.cpp de la machine d'inférence, les
// moteurs liés par leur adresse et ceux que Loom a installés. Les pages Moteurs,
// Modèles et le sélecteur de modèle s'en servent pour montrer chaque modèle avec
// le moteur qui le sert, et pour basculer de l'un à l'autre.
import { useEffect, useRef, useState, useStore } from '../../core/lib.js';
import { visibleRefresh } from '../../core/poll.js';
import { getLang, t } from '../../core/i18n.js';
import { get, post } from '../../core/api.js';
import { app, refreshEngineNode, refreshLibrary, refreshStatus, refreshWorkspace } from '../../core/state.js';
import { prompt, confirm, toast } from '../../ui/dialog.js';
import { engineLabel } from '../../core/engine-kinds.js';

export const CONNECTIONS = '/api/engines/connections';
export const kindLabel = engineLabel;
const failure = error => ({ ok: false, error: error.message });
const home = path => String(path || '').replace(/^\/(?:home|Users)\/[^/]+/, '~');

// « /home/x/IA/llama.cpp-b12977/llama-b12977/llama-server » → « llama.cpp-b12977 ».
export function buildName(bin) {
  const parts = String(bin || '').split(/[\\/]/).filter(Boolean);
  const top = parts.findIndex(p => /llama|prism/i.test(p) && !/^llama-server(\.exe)?$/i.test(p));
  return top >= 0 ? parts[top] : 'llama.cpp';
}

// Famille d'une build d'après son chemin : llama.cpp ou l'un de ses forks.
export function buildFamily(bin) {
  const path = String(bin || '').toLowerCase();
  return path.includes('prism') ? 'prismml-llama.cpp' : path.includes('ik_llama') ? 'ik_llama.cpp' : 'llama.cpp';
}

// Compilée sur la machine (dossier build/ d'un dépôt) ou binaire précompilé.
export function buildOrigin(bin) {
  return /[\\/]build[\\/](?:bin[\\/])?(?:release[\\/])?llama-server(?:\.exe)?$/i.test(String(bin || '')) ? 'compiled' : 'prebuilt';
}

// Les builds connues : celle par défaut (BIN), celles trouvées sur la machine
// et celles qu'un preset utilise. Chaque build a un nom distinct : sa famille
// et sa version, puis son dossier si deux builds se ressemblent.
export function llamaBuilds(llama, presets) {
  const paths = [];
  const add = path => { if (path && !paths.includes(path)) paths.push(path); };
  add(llama?.config_bin);
  (llama?.probes || []).forEach(add);
  (presets || []).forEach(p => add(p.bin));
  const versions = llama?.versions || {};
  const base = paths.map(path => versions[path] ? kindLabel(buildFamily(path)) + ' ' + versions[path] : buildName(path));
  const parent = path => { const parts = path.split(/[\\/]/).filter(Boolean); return parts[parts.indexOf(buildName(path)) - 1] || path; };
  const once = base.map((name, i) => base.filter(n => n === name).length > 1
    ? name + ' · ' + (buildName(paths[i]) !== name ? buildName(paths[i]) : parent(paths[i])) : name);
  return paths.map((path, i) => {
    const name = once.filter(n => n === once[i]).length > 1 ? once[i] + ' · ' + parent(path) : once[i];
    const isDefault = path === llama?.config_bin;
    const users = (presets || []).filter(p => p.bin ? p.bin === path : isDefault).map(p => p.name);
    return {
      type: 'llama', id: 'bin:' + path, name, path, short: home(path), kind: 'llama.cpp', family: buildFamily(path),
      origin: buildOrigin(path), version: versions[path] || '', isDefault, presets: users,
    };
  });
}

// Liste unique des moteurs liés : ceux de la machine d'inférence puis ceux
// enregistrés sur le serveur Loom quand ce n'est pas la même machine.
export async function loadLinks(node) {
  const remote = !!node && !node.direct;
  const [own, main] = await Promise.allSettled([
    get(CONNECTIONS, { retryAuth: false }), remote ? get(CONNECTIONS + '?scope=main', { retryAuth: false }) : Promise.resolve(null),
  ]);
  const host = remote ? node.hostname : app.get().serverInfo?.hostname || t('engines.loom_host');
  const list = [
    ...(own.value?.connections || []).map(p => ({ ...p, scope: remote ? 'node' : 'main', host: p.machine && p.machine !== 'local' ? p.name : host })),
    ...(main.value?.connections || []).map(p => ({ ...p, scope: 'main', host: app.get().serverInfo?.hostname || t('engines.loom_host') })),
  ];
  return { links: list.map(p => ({ ...p, type: 'link' })), ok: own.status === 'fulfilled' && !!own.value?.ok };
}

const scopeURL = scope => CONNECTIONS + (scope === 'main' ? '?scope=main' : '');

export async function refreshEverything() {
  await refreshEngineNode();
  await Promise.allSettled([refreshStatus(), refreshLibrary(), refreshWorkspace()]);
}

// Les refus du registre ont un texte traduit ; les autres erreurs restent telles quelles.
export function engineError(error) {
  if (/already uses this name/.test(error || '')) return t('engines.name_taken');
  if (/already linked/.test(error || '')) return t('engines.address_taken');
  if (/name required/.test(error || '')) return t('engines.name_required');
  return error || t('local.page.action_impossible');
}

async function connectionAction(scope, body) {
  const r = await post(scopeURL(scope), body).catch(failure);
  if (!r.ok) toast(engineError(r.error), 'err');
  return r.ok;
}

// Le moteur actuellement servi est-il un moteur lié (et non llama.cpp) ?
export function linkedEngineActive(status) {
  return !!status?.engine_direct && !status?.engine_managed;
}

// Revient à llama.cpp sur la machine d'inférence : détache le moteur lié
// actif, au niveau du serveur Loom ou du nœud.
export async function backToLlama() {
  const node = app.get().engineNode;
  if (node?.direct && !node.managed) return connectionAction('main', { action: 'unlink' });
  if (linkedEngineActive(app.get().status)) return connectionAction('node', { action: 'unlink' });
  return true;
}

export async function useBuild(build) {
  if (!await backToLlama()) return false;
  if (!build.isDefault) {
    const r = await post('/api/llamacpp/use', { mode: 'exist', bin: build.path }).catch(failure);
    if (!r.ok) { toast(r.error || t('local.page.action_impossible'), 'err'); return false; }
  }
  await refreshEverything();
  toast(t('engines.switched', { name: build.name }));
  return true;
}

// Un moteur installé par Loom redémarre par la route d'installation ; un
// moteur lié devient celui de Loom (ou du nœud) avec son modèle.
export async function useLink(link, model) {
  if (link.machine) {
    const r = await post('/api/engines/deploy', { action: 'start', connection_id: link.id }).catch(failure);
    if (!r.ok) { toast(r.error || t('local.page.action_impossible'), 'err'); return false; }
    toast(t('engines.starting', { name: link.name }));
    return true;
  }
  if (!await connectionAction(link.scope, { action: 'activate', id: link.id, ...(model ? { model } : {}) })) return false;
  await refreshEverything();
  toast(t('engines.switched', { name: link.name }));
  return true;
}

export async function renameLink(link) {
  const name = (await prompt(t('engines.rename'), { value: link.name, message: t('engines.rename_hint'), ok: t('ui.dialog.enregistrer') }))?.trim();
  if (!name || name === link.name) return false;
  return connectionAction(link.scope, { action: 'rename', id: link.id, name });
}

export async function removeLink(link) {
  if (!await confirm(t('engines.connection.delete'), t('engines.remove_hint', { name: link.name }), { ok: t('settings.page.retirer'), danger: true })) return false;
  const ok = await connectionAction(link.scope, { action: 'delete', id: link.id });
  if (ok) await refreshEverything();
  return ok;
}

// Données partagées par la page Moteurs : builds, liens et catalogue.
export function useEngineInventory() {
  const { node, presets, status } = useStore(app, s => ({ node: s.engineNode, presets: s.presets, status: s.status }));
  const [state, setState] = useState({ links: [], llama: null, catalog: null, loaded: false, error: false });
  const seq = useRef(0);
  const reload = async () => {
    const n = ++seq.current;
    const [links, llama, catalog] = await Promise.allSettled([
      loadLinks(node), get('/api/llamacpp', { retryAuth: false }), get('/api/engines/catalog', { retryAuth: false }),
    ]);
    if (n !== seq.current) return;
    setState({
      links: links.value?.links || [], llama: llama.value?.config_bin !== undefined ? llama.value : null,
      catalog: catalog.value?.engines ? catalog.value : null, loaded: true, error: !links.value?.ok,
    });
  };
  useEffect(() => { reload(); return () => { seq.current++; }; }, [node?.url, node?.direct, status?.engine_url, status?.engine_kind]);
  const builds = llamaBuilds(state.llama, presets);
  return { ...state, builds, reload, node, status };
}

// Ce que le moteur lié dit de lui : modèle chargé ou en veille, entrées,
// contexte, requêtes simultanées et réglages appliqués par défaut.
export function useEngineDetails(linked) {
  const [details, setDetails] = useState(null);
  useEffect(() => {
    if (!linked) { setDetails(null); return undefined; }
    return visibleRefresh(async alive => {
      const result = await get('/api/engine/details', { timeout: 6000, retryAuth: false }).catch(() => null);
      if (alive()) setDetails(result?.linked ? result : null);
    }, 10000);
  }, [linked]);
  return details;
}

const number = value => new Intl.NumberFormat(getLang(), { maximumFractionDigits: 2 }).format(value);

// Lignes « libellé : valeur » du moteur lié, dans un ordre stable.
export function linkedFacts(details) {
  if (!details) return [];
  const state = details.loading ? t('engines.model_loading') : details.loaded === true ? t('engines.model_loaded')
    : details.loaded === false ? t('engines.model_asleep') : '';
  const inputs = (details.inputs || []).map(i => ({ text: t('engines.input.text'), image: t('engines.input.image'), video: t('engines.input.video'), audio: t('engines.input.audio') })[i] || i);
  const sampling = Object.entries(details.sampling || {}).map(([k, v]) => (k === 'temperature' ? t('engines.temperature') : k) + ' ' + number(v));
  return [
    [t('engines.fact.state'), state + (details.busy ? ' · ' + t('engines.answering') : '')],
    [t('engines.fact.inputs'), inputs.join(', ')],
    [t('engines.fact.context'), details.context > 0 && t('engines.context', { n: number(details.context) })],
    [t('engines.fact.slots'), details.slots > 0 && String(details.slots)],
    [t('engines.fact.sampling'), sampling.join(' · ')],
    [t('engines.fact.version'), details.version],
    [t('engines.fact.address'), String(details.url || '').replace(/^https?:\/\//, '')],
  ].filter(([, value]) => value);
}
