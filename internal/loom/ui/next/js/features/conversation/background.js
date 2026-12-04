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
    <summary><span class="spinner" aria-hidden="true"></span>${t('conv.background.count', { n: tasks.length })}</summary>
    <ul class="cv-background-list">
      ${tasks.map(task => html`<li key=${task.id}>
        ${task.command ? html`<code>${task.command}</code>` : html`<span>${task.description}</span>`}
        <span class="cv-background-meta">
          ${task.kind === 'shell' ? t('conv.background.shell') : task.kind === 'agent' ? t('conv.background.agent') : t('conv.background.other')}
          ${task.startedAt > 0 && html`<span>${duration(Date.now() - task.startedAt)}</span>`}
        </span>
      </li>`)}
    </ul>
  </details>`;
}
