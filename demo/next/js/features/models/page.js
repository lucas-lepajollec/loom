// Onglet « Agents » de la page Modèles : les modèles de Loom proposés dans
// les agents (OpenCode, Pi…) qui acceptent un fournisseur compatible OpenAI.
import { html } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { usePhone } from '../../core/viewport.js';
import { SectionTabs } from '../../app/sections.js';
import { HarnessModels } from './harnesses.js';

export function HarnessesPage() {
  const phone = usePhone();
  return html`<div class="view page"><div class="page-in">
    <${SectionTabs} />
    ${!phone && html`<h1 class="sr">${t('models.harnesses_tab')}</h1>`}
    <${HarnessModels} />
  </div></div>`;
}
