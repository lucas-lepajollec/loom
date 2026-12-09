import { t } from '../../core/i18n.js';
import { post } from '../../core/api.js';
import { refreshLibrary, refreshStatus } from '../../core/state.js';
import { confirm, toast } from '../../ui/dialog.js';

const ask = () => confirm(t('local.page.decharger_le_modele'), t('local.page.la_vram_est_liberee_le_moteur_reste_pret'), { ok: t('local.page.decharger') });
const send = (path, body) => post(path, body, { timeout: 90_000 }).catch(e => ({ ok: false, error: e.message }));
async function done(r) {
  if (!r.ok) { toast(r.error || t('local.page.action_impossible'), 'err'); return false; }
  toast(t('engines.unloaded'));
  await Promise.allSettled([refreshStatus(), refreshLibrary()]);
  return true;
}

// Décharge le modèle du moteur actif, quel qu'il soit (llama.cpp de Loom ou
// moteur lié : Ollama, LM Studio, Strata, Basalt, vLLM…), ou d'un moteur lié
// précis (actif ou non : une discussion peut l'avoir chargé). Sans nom de
// modèle, tous ses modèles chargés. Le moteur reste prêt.
export async function unloadModel(model = '', link = '') {
  if (!await ask()) return false;
  return done(link
    ? await send('/api/engines/connections', { action: 'unload', id: link, model })
    : await send('/api/unload', model ? { model } : {}));
}

// Libère la carte graphique : le moteur de Loom et chaque moteur lié.
export async function unloadAll() {
  if (!await ask()) return false;
  return done(await send('/api/engines/connections', { action: 'unload_all' }));
}
