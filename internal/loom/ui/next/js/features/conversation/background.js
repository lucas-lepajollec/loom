import { t } from '../../core/i18n.js';
import { html, useEffect, useState } from '../../core/lib.js';
import { visibleConnection } from '../../core/poll.js';
import { api } from '../agents/client.js';
import { duration } from './turns.js';

export function BackgroundTasks({ sessionId, live }) {
  return sessionId ? html`<${SessionBackgroundTasks} key=${sessionId} sessionId=${sessionId} live=${live} />` : null;
}

function SessionBackgroundTasks({ sessionId, live }) {
  const [snapshot, setSnapshot] = useState(null);
  const tasks = snapshot?.tasks ?? [];
  const polling = !snapshot?.unavailable && (!snapshot || live || tasks.length > 0);

  useEffect(() => {
    if (!polling) return;
    return visibleConnection(async ({ signal, alive, retry }) => {
      try {
        const result = await api.backgroundTasks(sessionId, { signal });
        if (alive()) setSnapshot({ tasks: Array.isArray(result?.tasks) ? result.tasks : [] });
      } catch (error) {
        if (!alive()) return;
        if (error.status === 404) setSnapshot({ unavailable: true });
        else setSnapshot(previous => previous ?? { tasks: [] });
      } finally {
        retry();
      }
    }, 3000);
  }, [sessionId, polling]);

  if (!tasks.length) return null;
  return html`<details class="cv-background">
    <summary>
      <span class="cv-bg-dot" aria-hidden="true"></span>
      <span class="cv-bg-title">${t('conv.background.count', { n: tasks.length })}</span>
      <span class="grow"></span>
      <span class="cv-bg-caret" aria-hidden="true"></span>
    </summary>
    <ul class="cv-background-list">
      ${tasks.map(task => html`<li key=${task.id}>
        <span class="cv-bg-kind">${task.kind === 'shell' ? t('conv.background.shell') : task.kind === 'agent' ? t('conv.background.agent') : t('conv.background.other')}</span>
        ${task.command ? html`<code class="trunc" title=${task.command}>${task.command}</code>` : html`<span class="trunc" title=${task.description}>${task.description}</span>`}
        ${task.startedAt > 0 && html`<span class="cv-background-meta">${duration(Date.now() - task.startedAt)}</span>`}
      </li>`)}
    </ul>
  </details>`;
}
