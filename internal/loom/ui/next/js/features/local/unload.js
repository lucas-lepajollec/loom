import { t } from '../../core/i18n.js';
import { post } from '../../core/api.js';
import { refreshLibrary, refreshStatus } from '../../core/state.js';
import { confirm, toast } from '../../ui/dialog.js';

// Décharge le modèle du moteur actif, quel qu'il soit (llama.cpp de Loom ou
// moteur lié : Ollama, LM Studio, routeur llama.cpp, vLLM, SGLang…). Sans
// nom, tous ses modèles chargés. Le moteur reste prêt.
export async function unloadModel(model = '') {
  if (!await confirm(t('local.page.decharger_le_modele'), t('local.page.la_vram_est_liberee_le_moteur_reste_pret'), { ok: t('local.page.decharger') })) return false;
  const r = await post('/api/unload', model ? { model } : {}, { timeout: 70_000 }).catch(e => ({ ok: false, error: e.message }));
  if (!r.ok) { toast(r.error || t('local.page.action_impossible'), 'err'); return false; }
  toast(t('engines.unloaded'));
  await Promise.allSettled([refreshStatus(), refreshLibrary()]);
  return true;
}
