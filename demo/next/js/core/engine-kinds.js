// Noms lisibles des moteurs d'inférence, partagés par la barre latérale et
// les pages Moteurs et Modèles.
import { t } from './i18n.js';

export const KIND_LABEL = {
  'llama.cpp': 'llama.cpp', 'ik_llama.cpp': 'ik_llama.cpp', 'prismml-llama.cpp': 'llama.cpp PrismML', vllm: 'vLLM', sglang: 'SGLang',
  mlx: 'MLX', ollama: 'Ollama', lmstudio: 'LM Studio', tabbyapi: 'TabbyAPI', koboldcpp: 'KoboldCpp', lemonade: 'Lemonade',
  strata: 'Strata', basalt: 'Basalt', 'mistral.rs': 'mistral.rs', ktransformers: 'KTransformers', exo: 'exo',
  get openai() { return t('local.page.serveur_compatible_openai'); },
};

export const engineLabel = kind => KIND_LABEL[kind] || kind || 'llama.cpp';
