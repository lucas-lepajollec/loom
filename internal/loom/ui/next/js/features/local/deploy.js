import { html, useState, useEffect, useRef, fmtBytes } from '../../core/lib.js';
import { get, post } from '../../core/api.js';
import { t } from '../../core/i18n.js';
import { visibleRefresh } from '../../core/poll.js';
import { ListPick } from '../../ui/listpick.js';
import { FolderPicker } from '../../ui/folder.js';
import { Icon } from '../../ui/icons.js';
import { confirm, toast } from '../../ui/dialog.js';
import { copyText } from '../../ui/clipboard.js';
import { newDiscussion } from '../chat/engine.js';
import { refreshEngineSelection, selectLibrary } from './engines.js';

const path = '/api/engines/deploy';
const copy = (key, vars) => t(['engines', 'deploy', key].join('.'), vars);
const empty = [];

function DeploymentGuide({ option, target, busy, scan, link }) {
  const canPair = target.mode === 'ssh' && target.host.os === 'linux';
  const mayDetect = option.port && option.reason !== 'node_version';
  return html`<div class="models-row engine-deploy-guide">
    <div class="models-row-main">
      <b>${copy('error.' + option.reason)}</b>
      ${option.hint && html`<small>${t(['engines', 'install', option.hint].join('.'))}</small>`}
      ${option.command && html`<pre class="engine-snippet mono">${option.command}</pre>`}
      ${mayDetect && html`<small>${copy(canPair ? 'guide_pair' : option.detected ? 'detected' : 'guide_scan', { port: option.port })}</small>`}
      <div class="models-actions">
        ${option.guide && html`<a class="btn sm" href=${option.guide} target="_blank" rel="noopener noreferrer">${t('engines.install_guide')}</a>`}
        ${option.command && html`<button type="button" class="btn sm" onClick=${async () => toast(await copyText(option.command) ? t('api.copied', { what: t('engines.install_command') }) : t('settings.page.copie_refusee'))}>${t('local.page.copier')}</button>`}
        ${mayDetect && !canPair && html`<button type="button" class="btn sm" disabled=${busy} onClick=${scan}>${t('engines.scan')}</button>`}
        ${mayDetect && (option.detected || canPair) && html`<button type="button" class="btn sm primary" disabled=${busy} onClick=${link}>${copy('link_detected')}</button>`}
      </div>
    </div>
  </div>`;
}

export function EngineDeployment({ initialMachine, children }) {
  const [machines, setMachines] = useState(empty);
  const [machine, setMachine] = useState(initialMachine);
  const [target, setTarget] = useState(null);
  const [kind, setKind] = useState('');
  const [job, setJob] = useState(null);
  const [directories, setDirectories] = useState({});
  const [names, setNames] = useState({});
  const [variants, setVariants] = useState({});
  const [picking, setPicking] = useState(false);
  const [error, setError] = useState('');
  const [pending, setPending] = useState(false);
  const [attempt, retry] = useState(0);
  const requestedKind = useRef('');
  const watchedJob = useRef('');
  const seen = useRef(0);
  useEffect(() => {
    const controller = new AbortController();
    get('/api/machines', { signal: controller.signal }).then(r => setMachines(r.machines || empty)).catch(() => {});
    return () => controller.abort();
  }, []);
  useEffect(() => {
    const controller = new AbortController();
    setTarget(null); setError('');
    get(path + '/target?machine=' + encodeURIComponent(machine), { signal: controller.signal, timeout: 16000 })
      .then(r => {
        if (controller.signal.aborted) return;
        if (!r.ok) { setError(copy('target_error')); return; }
        setTarget(r);
        setKind(r.options.find(o => o.kind === requestedKind.current)?.kind || r.options.find(o => o.model)?.kind || r.options[0]?.kind || '');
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
          selectLibrary(['llama.cpp', 'prismml-llama.cpp'].includes(r.job.kind) ? 'llama' : r.job.kind);
          await refreshEngineSelection();
        }
      }
    };
    const stop = visibleRefresh(refresh, 1600);
    return () => { stop(); controller.abort(); };
  }, []);

  const option = target?.options.find(o => o.kind === kind);
  const selection = machine + '/' + kind;
  const defaultDirectory = option?.directory || target?.install_root || '';
  const directory = directories[selection] ?? defaultDirectory;
  const machineName = machine === 'local' ? t('api.this_machine') : machines.find(m => m.id === machine)?.name || machine;
  const name = names[selection] ?? (option ? option.name + ' · ' + machineName : '');
  const setDirectory = value => setDirectories(previous => ({ ...previous, [selection]: value }));
  const model = option?.models?.includes(variants[selection]) ? variants[selection] : option?.model;
  const installFolder = option?.model && (target.install_root || target.mode === 'ssh');
  const browse = requested => get(path + '/folders?machine=' + encodeURIComponent(machine) + '&path=' + encodeURIComponent(requested));
  const list = [{ value: 'local', label: t('api.this_machine') }, ...machines.map(m => ({ value: m.id, label: m.name, sub: m.user ? 'SSH' : 'Loom Node' }))];
  const run = async body => {
    setPending(true);
    ++seen.current;
    const result = await post(path, body).catch(e => ({ ok: false, error: e.message }));
    if (result.ok && result.job) {
      if (result.job.running) watchedJob.current = result.job.id;
      setJob(result.job);
    }
    if (!result.ok) toast(['directory', 'directory_taken'].includes(result.error) ? copy('error.' + result.error) : /name/.test(result.error || '') ? t('engines.name_taken') : result.error || copy('request_error'), 'err');
    setPending(false);
  };
  const chooseEngine = value => {
    requestedKind.current = value;
    setKind(value);
  };
  const selectEngine = value => {
    chooseEngine(value);
    document.getElementById('engine-deploy-title')?.scrollIntoView({ block: 'nearest' });
  };
  const start = async e => {
    e?.preventDefault();
    if (!option?.model || job?.running || pending) return;
    if (target.mode === 'ssh' && !await confirm(copy('ssh_title'), copy('ssh_confirm'), { ok: copy('start') })) return;
    await run({ action: 'start', machine, kind, model, name: name.trim(), ...(directory && directory !== defaultDirectory ? { directory } : {}) });
  };
  const link = async () => {
    if (target.mode === 'ssh' && !await confirm(copy('ssh_title'), copy('ssh_link_confirm'), { ok: copy('link_detected') })) return;
    await run({ action: 'link', machine, kind });
  };
  const chat = async () => {
    if (pending) return;
    setPending(true);
    try {
      await refreshEngineSelection();
      const { connections } = await get('/api/engines/connections?scope=main');
      const profile = connections?.find(p => p.active && p.machine === job.machine && p.kind === job.kind && p.model === job.model);
      if (!profile) {
        toast(copy('error.selection_changed'), 'err');
        return;
      }
      await newDiscussion('', { localModel: { model: profile.served_model || job.model, name: job.model.split('/').pop() } });
    } catch (e) {
      toast(e.message, 'err');
    } finally { setPending(false); }
  };
  const busy = pending || job?.running;
  const memory = target?.host?.vram_mib || target?.host?.ram_mib;
  const scan = () => retry(value => value + 1);
  const setup = html`<section class="models-group" aria-label=${copy('title')}>
    <div class="models-card engine-deploy">
      <form class="models-row engine-deploy-form" onSubmit=${start}>
        ${target && html`<small id="engine-deploy-title" class="models-row-main">${[target.host.os, target.host.arch, ...(target.host.accelerators || []), memory ? fmtBytes(memory * 1048576) : ''].filter(Boolean).join(' · ')}</small>`}
        <label class="field"><span>${copy('machine')}</span>
          <${ListPick} label=${copy('machine')} value=${machine} options=${list} onChange=${setMachine} disabled=${busy} /></label>
        <label class="field"><span>${copy('engine')}</span>
          <${ListPick} label=${copy('engine')} value=${kind} options=${(target?.options || []).map(o => ({ value: o.kind, label: o.name, sub: o.reason ? copy('guide_label') : '' }))} onChange=${chooseEngine} disabled=${busy || !target?.options.length} /></label>
      </form>
      ${option?.model && html`<div class="models-row engine-deploy-folder">
        <label class="field models-row-main"><span>${t('engines.connection.name')}</span>
          <input class="input" value=${name} disabled=${busy} onInput=${e => setNames(previous => ({ ...previous, [selection]: e.target.value }))} />
          <small>${t('engines.name_hint')}</small></label>
      </div>`}
      ${installFolder && html`<div class="models-row engine-deploy-folder">
        <label class="field models-row-main"><span>${copy('directory')}</span>
          <input class="input mono" value=${directory} disabled=${busy} placeholder=${copy('directory_default')} onInput=${e => setDirectory(e.target.value)} /></label>
        ${target.mode !== 'ssh' && html`<button type="button" class="btn sm" disabled=${busy} onClick=${() => setPicking(true)}>${copy('directory_browse')}</button>`}
      </div>`}
      ${picking && html`<${FolderPicker} title=${copy('directory')} start=${directories[selection] || option?.directory || ''} listFolders=${browse}
        onClose=${() => setPicking(false)} onPick=${value => { setDirectory(value); setPicking(false); }} />`}
      ${option?.model && html`<div class="models-row engine-deploy-summary"><div class="models-row-main"><small>${copy('recommended', { model: option.model })}</small>
        ${option.models?.length > 1 && html`<${ListPick} label=${copy('variant')} value=${model} disabled=${busy}
          options=${option.models.map(value => ({ value, label: value.endsWith('-mtp.gguf') ? copy('variant_mtp') : copy('variant_standard') }))}
          onChange=${value => setVariants(previous => ({ ...previous, [selection]: value }))} />`}
        ${option.cpu_fallback && html`<small class="models-warning">${copy('prism_cpu')}</small>`}
        ${kind === 'ollama' && html`<small>${copy('ollama_portable')}</small>`}
        ${target.mode === 'ssh' && html`<small>${copy('ssh_summary')}</small>`}</div></div>`}
      ${option && !option.reason && html`<div class="models-row engine-deploy-action">
        <button type="button" class="btn primary" disabled=${busy || !option?.model || !name.trim()} onClick=${start}><${Icon} n="play" />${copy(option?.installed ? 'start_installed' : 'start')}</button>
      </div>`}
      ${option?.reason && html`<${DeploymentGuide} option=${option} target=${target} busy=${busy} scan=${scan} link=${link} />`}
      ${!target && !error && html`<div class="models-row" role="status"><span class="spinner"></span>${copy('checking')}</div>`}
      ${target && !option && html`<div class="models-row" role="status">${copy(target.mode === 'ssh' && target.host.os !== 'linux' ? 'ssh_linux' : 'no_engine')}</div>`}
      ${error && html`<div class="models-row" role="alert"><div class="models-row-main">${error}</div><button class="btn sm" onClick=${scan}>${t('access.retry')}</button></div>`}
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
  </section>`;
  return children({ setup, busy, target, selectEngine, job, activate: id => run({ action: 'start', connection_id: id }) });
}
