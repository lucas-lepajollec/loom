import { html, useState, useEffect, useRef, fmtBytes } from '../../core/lib.js';
import { get, post } from '../../core/api.js';
import { t } from '../../core/i18n.js';
import { visibleRefresh } from '../../core/poll.js';
import { ListPick } from '../../ui/listpick.js';
import { Icon } from '../../ui/icons.js';
import { confirm, toast } from '../../ui/dialog.js';
import { newDiscussion } from '../chat/engine.js';
import { refreshEngineSelection, selectLibrary } from './engines.js';

const path = '/api/engines/deploy';
const copy = (key, vars) => t(['engines', 'deploy', key].join('.'), vars);
const empty = [];

export function EngineDeployment({ initialMachine, children }) {
  const [machines, setMachines] = useState(empty);
  const [machine, setMachine] = useState(initialMachine);
  const [target, setTarget] = useState(null);
  const [kind, setKind] = useState('');
  const [job, setJob] = useState(null);
  const [error, setError] = useState('');
  const [pending, setPending] = useState(false);
  const [attempt, retry] = useState(0);
  const watchedJob = useRef('');
  const seen = useRef(0);
  useEffect(() => {
    const controller = new AbortController();
    get('/api/machines', { signal: controller.signal }).then(r => setMachines(r.machines || empty)).catch(() => {});
    return () => controller.abort();
  }, []);
  useEffect(() => {
    const controller = new AbortController();
    setTarget(null); setKind(''); setError('');
    get(path + '/target?machine=' + encodeURIComponent(machine), { signal: controller.signal, timeout: 16000 })
      .then(r => {
        if (controller.signal.aborted) return;
        if (!r.ok) { setError(copy('target_error')); return; }
        setTarget(r);
        setKind(r.options.find(o => o.model)?.kind || '');
      })
      .catch(() => { if (!controller.signal.aborted) setError(copy('target_error')); });
    return () => controller.abort();
  }, [machine, attempt]);
  useEffect(() => {
    const controller = new AbortController();
    const refresh = async () => {
      const seq = ++seen.current;
      const r = await get(path, { signal: controller.signal }).catch(() => null);
      if (controller.signal.aborted || seq !== seen.current || !r?.ok) return;
      setJob(r.job || null);
      if (r.job?.running) watchedJob.current = r.job.id;
      else if (r.job?.id === watchedJob.current) {
        watchedJob.current = '';
        if (r.job.phase === 'ready') {
          selectLibrary(r.job.kind === 'llama.cpp' ? 'llama' : r.job.kind);
          await refreshEngineSelection();
        }
      }
    };
    const stop = visibleRefresh(refresh, 1600);
    return () => { stop(); controller.abort(); };
  }, []);

  const option = target?.options.find(o => o.kind === kind);
  const list = [{ value: 'local', label: t('api.this_machine') }, ...machines.map(m => ({ value: m.id, label: m.name, sub: m.user ? 'SSH' : 'Loom Node' }))];
  const run = async body => {
    setPending(true);
    ++seen.current;
    const result = await post(path, body).catch(e => ({ ok: false, error: e.message }));
    if (result.ok && result.job) {
      if (result.job.running) watchedJob.current = result.job.id;
      setJob(result.job);
    }
    if (!result.ok) toast(result.error || copy('request_error'), 'err');
    setPending(false);
  };
  const start = async e => {
    e.preventDefault();
    if (!option?.model || job?.running || pending) return;
    if (target.mode === 'ssh' && !await confirm(copy('ssh_title'), copy('ssh_confirm'), { ok: copy('start') })) return;
    await run({ action: 'start', machine, kind, model: option.model });
  };
  const chat = async () => {
    if (pending) return;
    setPending(true);
    try {
      await refreshEngineSelection();
      const { connections } = await get('/api/engines/connections?scope=main');
      if (!connections?.some(p => p.active && p.machine === job.machine && p.kind === job.kind && p.model === job.model)) {
        toast(copy('error.selection_changed'), 'err');
        return;
      }
      await newDiscussion('', { localModel: { model: job.model, name: job.model.split('/').pop() } });
    } catch (e) {
      toast(e.message, 'err');
    } finally { setPending(false); }
  };
  const busy = pending || job?.running;
  const memory = target?.host?.vram_mib || target?.host?.ram_mib;
  return html`<section class="models-group" aria-labelledby="engine-deploy-title">
    <div class="models-card engine-deploy">
      <form class="models-row engine-deploy-form" onSubmit=${start}>
        <div class="models-row-main">
          <h2 id="engine-deploy-title">${copy('title')}</h2>
          ${target && html`<small>${[target.host.os, target.host.arch, ...(target.host.accelerators || []), memory ? fmtBytes(memory * 1048576) : ''].filter(Boolean).join(' · ')}</small>`}
        </div>
        <label class="field"><span>${copy('machine')}</span>
          <${ListPick} label=${copy('machine')} value=${machine} options=${list} onChange=${setMachine} disabled=${busy} /></label>
        <label class="field"><span>${copy('engine')}</span>
          <${ListPick} label=${copy('engine')} value=${kind} options=${(target?.options || []).filter(o => o.model).map(o => ({ value: o.kind, label: o.name }))} onChange=${setKind} disabled=${busy || !option} /></label>
        <div class="engine-deploy-action">
          <button type="submit" class="btn primary" disabled=${busy || !option?.model}><${Icon} n="play" />${copy(option?.installed ? 'start_installed' : 'start')}</button>
        </div>
      </form>
      ${option?.model && html`<div class="models-row engine-deploy-summary"><div class="models-row-main"><small>${copy('recommended', { model: option.model })}</small>
        ${target.mode === 'ssh' && html`<small>${copy('ssh_summary')}</small>`}</div></div>`}
      ${!target && !error && html`<div class="models-row" role="status"><span class="spinner"></span>${copy('checking')}</div>`}
      ${target && !option && html`<div class="models-row" role="status">${copy(target.mode === 'ssh' && target.host.os !== 'linux' ? 'ssh_linux' : 'no_engine')}</div>`}
      ${error && html`<div class="models-row" role="alert"><div class="models-row-main">${error}</div><button class="btn sm" onClick=${() => retry(attempt + 1)}>${t('access.retry')}</button></div>`}
      ${job && html`<div class="models-row engine-deploy-job">
        <div class="models-row-main" role="status">
          <b>${job.running && html`<span class="spinner"></span>`} ${copy(job.phase)}</b>
          ${job.model && html`<small>${job.model}</small>`}
          ${Number.isInteger(job.percent) && html`<progress aria-label=${copy(job.phase)} max="100" value=${job.percent}></progress>`}
          ${job.detail && html`<small class="models-warning">${copy('error.' + job.detail)}</small>`}
          ${job.phase === 'approval' && html`<small>${copy('approval_hint')}</small>`}
        </div>
        ${job.running && job.phase !== 'connecting' && html`<button class="btn" disabled=${pending || job.phase === 'cancelling'} onClick=${() => run({ action: 'cancel', job_id: job.id })}>${t('ui.dialog.annuler')}</button>`}
        ${job.phase === 'ready' && html`<div class="models-actions"><a class="btn" href="#/local">${t('local.page.bibliotheque')}</a><button class="btn primary" disabled=${pending} onClick=${chat}>${copy('chat')}</button></div>`}
      </div>`}
    </div>
  </section>
  ${typeof children === 'function' ? children({ busy, activate: id => run({ action: 'start', connection_id: id }) }) : children}`;
}
