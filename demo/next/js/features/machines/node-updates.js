import { get, post } from '../../core/api.js';
import { html, useState } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { confirm, toast } from '../../ui/dialog.js';
import { Icon } from '../../ui/icons.js';

export function refreshUpdateNotices() {
  globalThis.window?.dispatchEvent(new Event('loom:updates-changed'));
}

export const nodeUpdateURL = id => '/api/machines/' + encodeURIComponent(id) + '/node/update';

// Use the same channel, version guard and authentication as the machine card.
export async function readNodeUpdates(machines) {
  const list = machines ?? (await get('/api/machines', { timeout: 15000 })).machines ?? [];
  const nodes = list.filter(m => m.id !== 'local' && (m.node_id || m.node_url));
  const results = [];
  for (let i = 0; i < nodes.length; i += 4) {
    results.push(...await Promise.all(nodes.slice(i, i + 4).map(async machine => {
      const endpoint = nodeUpdateURL(machine.id);
      try {
        const info = await get(endpoint, { timeout: 10000 });
        return { machine, endpoint, info, error: info.error };
      } catch (e) {
        return { machine, endpoint, error: e.message };
      }
    })));
  }
  return results;
}

function checkIssues(checks) {
  return checks.flatMap(({ machine, info, error }) => {
    const issue = error || (info?.available && !info.can_apply && (info.apply_reason || t('updates.setup')));
    return issue ? [machine.name + ' · ' + issue] : [];
  });
}

export async function installNodeUpdates(checks, waitForVersion, progress) {
  const messages = checkIssues(checks);
  for (const { machine, endpoint, info, error } of checks) {
    if (error || !info?.available || !info.can_apply) continue;
    progress(machine.name);
    const result = await post(endpoint + '/apply', { version: info.latest }, { timeout: 8 * 60 * 1000 });
    if (!result.ok) messages.push(machine.name + ' · ' + (result.error || t('updates.failed')));
    else if (!result.restarting) messages.push(machine.name + ' · ' + t('updates.restart_manual') + ' ' + (result.restart || ''));
    else if (!await waitForVersion(result.version, get, undefined, undefined, endpoint + '/ping')) {
      messages.push(machine.name + ' · ' + t('updates.restart_pending'));
    }
  }
  refreshUpdateNotices();
  return messages;
}

export function UpdateAllNodes({ machines, onDone, waitForVersion }) {
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const [issues, setIssues] = useState([]);
  const run = async () => {
    setBusy(true);
    setIssues([]);
    setMessage(t('settings.page.verifier'));
    try {
      const checks = await readNodeUpdates(machines);
      const ready = checks.filter(c => !c.error && c.info?.available && c.info.can_apply);
      if (!ready.length) {
        const failures = checkIssues(checks);
        setIssues(failures);
        setMessage(failures.length ? '' : t('updates.nodes_current'));
        return;
      }
      if (!await confirm(t('updates.nodes_all'), ready.map(c => c.machine.name + ' · ' + c.info.latest).join('\n'), { ok: t('updates.install') })) {
        setMessage('');
        return;
      }
      const failures = await installNodeUpdates(checks, waitForVersion, name => setMessage(name + ' · ' + t('updates.installing')));
      setIssues(failures);
      setMessage(failures.length ? '' : t('updates.nodes_done'));
      if (!failures.length) toast(t('updates.nodes_done'));
      onDone();
    } catch (e) {
      setMessage('');
      setIssues([e.message]);
    } finally { setBusy(false); }
  };
  return html`<div class="node-update-all">
    <button type="button" class="btn sm" disabled=${busy} onClick=${run}><${Icon} n="download" />${t('updates.nodes_all')}</button>
    ${message && html`<small role="status">${message}</small>`}
    ${issues.length > 0 && html`<ul role="alert">${issues.map(issue => html`<li key=${issue}>${issue}</li>`)}</ul>`}
  </div>`;
}
