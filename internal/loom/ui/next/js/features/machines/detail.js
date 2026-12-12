import { html, useState, useRef, useEffect } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { get, post } from '../../core/api.js';
import { go } from '../../core/state.js';
import { Icon } from '../../ui/icons.js';
import { OverflowMenu, Switch } from '../../ui/controls.js';
import { confirm, prompt, toast } from '../../ui/dialog.js';
import { machineFilesRoute } from '../files/location.js';
import { FolderPicker } from '../../ui/folder.js';
import { addressWithPort, MachineMigration, NodeModules, nodeAddress, PairDialog } from './pairing.js';
import {
  home, MachineStatus, MachineTerminalButton, MachineTerminals, MachineVersion, ResourceMeters, useMachineLoom,
} from './cards.js';

export const MachinesBack = () => html`<a class="btn machine-back" href="#/machines"><${Icon} n="left" />${t('settings.machines.machines')}</a>`;

function MachineSection({ title, children }) {
  return html`<section class="machine-section"><h2>${title}</h2><div class="card">${children}</div></section>`;
}

function FilesRoot({ machine, available, revision }) {
  const [folder, setFolder] = useState(null);
  useEffect(() => {
    if (!available) return;
    const controller = new AbortController();
    get('/api/files/root?machine=' + encodeURIComponent(machine), { signal: controller.signal, timeout: 10000 })
      .then(setFolder).catch(() => { if (!controller.signal.aborted) setFolder(null); });
    return () => controller.abort();
  }, [machine, available, revision]);
  return html`<div class="machine-file-root">
    <small>${t('files.root')}</small>
    ${available && folder?.root
      ? html`<code class="mono">${folder.root}</code>${folder.exists === false && html`<small class="machine-update">${t('settings.machines.files_root_missing')}</small>`}`
      : html`<small>${t('settings.machines.files_root_unavailable')}</small>`}
  </div>`;
}

function FilesSection({ machine, revision }) {
  const target = machine.id;
  return html`<${MachineSection} title=${t('files.title')}>
    <div class="machine-row">
      <div class="machine-row-text">
        <b>${t('files.title')}</b>
        <${FilesRoot} machine=${target} available=${true} revision=${revision} />
      </div>
      <div class="machine-actions">
        <a class="btn sm" href=${'#/files/' + encodeURIComponent(machineFilesRoute(target))}>${t('settings.machines.open_files')}</a>
      </div>
    </div>
  </${MachineSection}>`;
}

// Les modules du nœud se règlent ici, depuis Loom : jamais sur la machine.
function NodeModuleSwitches({ machine, modules, onChange }) {
  const [busy, setBusy] = useState('');
  const [local, setLocal] = useState(null);
  const current = local || modules;
  const rows = [
    ['terminal', t('machines.module.terminal_files'), t('machines.module.terminal_hint')],
    ['observe', t('machines.module.observe'), t('machines.module.observe_hint')],
  ];
  const toggle = async (id, enabled) => {
    setBusy(id);
    const r = await post('/api/machines/' + encodeURIComponent(machine.id) + '/node/modules', { module: id, enabled }).catch(e => ({ ok: false, error: e.message }));
    setBusy('');
    if (!r.ok) return toast(r.error || t('common.error'), 'err');
    setLocal(r.modules);
    onChange();
  };
  return rows.map(([id, label, hint]) => html`<div class="machine-row" key=${id}>
    <div class="machine-row-text"><b>${label}</b><small>${hint}</small></div>
    <${Switch} label=${label} checked=${current.includes(id)} disabled=${!!busy} onChange=${value => toggle(id, value)} />
  </div>`);
}

function MachineConnection({ machine, node, onChange }) {
  const [pairing, setPairing] = useState(false);
  const isLocal = machine.id === 'local';
  const linked = node?.linked || machine.node_id;
  const legacySSH = machine.user && !linked;
  const address = nodeAddress(machine, node);
  const ssh = machine.user && machine.host && machine.user + '@' + addressWithPort(machine.host, machine.port || 22);
  return html`<${MachineSection} title=${t('settings.machines.connection')}>
    ${isLocal ? html`<div class="machine-row">
      <div class="machine-row-text"><b>${t('settings.machines.interface')}</b><small class="mono">${location.host}</small></div>
      ${machine.user && html`<span class="mono">${[machine.user, home(machine.home)].filter(Boolean).join(' · ')}</span>`}
    </div>` : html`
      <div class="machine-row">
        <div class="machine-row-text"><b>${t('settings.machines.ssh')}</b><small class="mono">${ssh || t('settings.machines.ssh_unconfigured')}</small></div>
        ${legacySSH && html`<div class="machine-actions">
          <${MachineMigration} m=${machine} onChange=${onChange} />
        </div>`}
      </div>
      <div class="machine-row">
        <div class="machine-row-text"><b>${t('node.address')}</b><small class="mono">${node?.url || machine.node_url || (machine.node_id ? '—' : t('machines.node.not_paired'))}</small></div>
        ${!legacySSH && html`<div class="machine-actions"><button class="btn sm" onClick=${() => setPairing(true)}>${linked ? t('machines.node.repair') : t('machines.pair.ok')}</button></div>`}
      </div>
      ${linked ? html`<${NodeModuleSwitches} machine=${machine} modules=${machine.modules || node?.modules || []} onChange=${onChange} />`
        : html`<div class="machine-row">
        <div class="machine-row-text"><b>${t('settings.machines.node_modules')}</b></div>
        <${NodeModules} modules=${node?.modules || machine.modules} />
      </div>`}`}
    <div class="machine-row">
      <div class="machine-row-text"><b>${t('startup.title')}</b></div>
      <div class="machine-actions"><a class="btn sm" href="#/settings/startup">${t('settings.machines.startup_settings')}</a></div>
    </div>
    ${pairing && html`<${PairDialog} start=${{ address, machine_id: machine.id }} onClose=${result => { setPairing(false); if (result) onChange(); }} />`}
  </${MachineSection}>`;
}

function WorkingFolders({ machine, onChange }) {
  const [saved, setSaved] = useState(null);
  const [pick, setPick] = useState(false);
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  const folders = saved ?? (Array.isArray(machine.folders) ? machine.folders : []);
  const save = async next => {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    try {
      const result = await post('/api/machines/folders', { machine: machine.id, folders: next });
      if (!result.ok) return toast(result.error || t('settings.machines.enregistrement_impossible'), 'err');
      setSaved(result.folders);
      onChange();
    } finally {
      pending.current = false;
      setBusy(false);
    }
  };
  const add = async () => {
    if (machine.id === 'local') return setPick(true);
    const value = await prompt(t('settings.machines.dossier_sur') + machine.name, {
      placeholder: (machine.home || '') + t('settings.machines.projet'),
      ok: t('settings.machines.ajouter'),
    });
    if (value) save([...folders, value]);
  };
  return html`<${MachineSection} title=${t('settings.machines.dossiers_de_travail')}>
    ${!folders.length && html`<p class="machine-section-note muted">${t('settings.machines.no_folders')}</p>`}
    ${folders.map(folder => html`<div class="machine-row machine-folder" key=${folder}>

      <div class="machine-row-text mono" title=${folder}>${home(folder)}</div>
      <div class="machine-actions">
        <${MachineTerminalButton} machine=${machine} dir=${folder} small />
        <button class="icon-btn" aria-label=${t('settings.machines.retirer_2') + ' ' + home(folder)} disabled=${busy} onClick=${() => save(folders.filter(path => path !== folder))}><${Icon} n="close" /></button>
      </div>
    </div>`)}
    <div class="machine-row"><button class="btn sm" disabled=${busy} onClick=${add}>${t('settings.machines.ajouter_un_dossier')}</button></div>
    ${pick && html`<${FolderPicker} start="" onClose=${() => setPick(false)} onPick=${folder => { setPick(false); save([...folders, folder]); }} />`}
  </${MachineSection}>`;
}

export function MachineDetail({ machine, metric, terminals, names, test, onTest, onEdit, onChange, revision, phone }) {
  const loom = useMachineLoom(machine, metric, revision, true);
  const isLocal = machine.id === 'local';
  const address = isLocal ? location.host : loom.node?.url || machine.host;
  const remove = async () => {
    if (!await confirm(t('settings.machines.retirer') + machine.name, t('settings.machines.ses_harnesses_disparaissent_de_loom_les_discussions_deja_faites_r'), { ok: t('settings.machines.retirer_2'), danger: true })) return;
    const result = await post('/api/machines/delete', { id: machine.id });
    if (!result.ok) return toast(result.error || t('settings.machines.suppression_impossible'), 'err');
    onChange();
    go('machines');
  };
  const items = isLocal ? [
    { icon: 'info', label: t('settings.page.mises_a_jour'), run: () => go('settings', 'about') },
    { icon: 'power', label: t('startup.title'), run: () => go('settings', 'startup') },
  ] : [
    { icon: 'edit', label: t('settings.machines.modifier'), run: onEdit },
    { icon: 'refresh', label: test?.busy ? t('settings.machines.verification') : t('settings.machines.test_connection'), run: onTest },
    '-',
    { icon: 'trash', label: t('settings.machines.retirer_2'), danger: true, run: remove },
  ];
  const resources = html`<${MachineSection} title=${t('settings.machines.resources')}><div class="machine-resource-body"><${ResourceMeters} metric=${metric} detailed /></div></${MachineSection}>`;
  const version = html`<${MachineVersion} machine=${machine} loom=${loom} />`;
  return html`
    ${!phone && html`<div class="machine-detail-top"><${MachinesBack} /></div>`}
    <header class="machine-detail-hero">
      <div class="machine-detail-head">
        <div class="machine-detail-identity">
          <div class="machine-row-text">
            <h1 class=${phone ? 'phone-management-title' : undefined}>${machine.name}</h1>
            <div class="machine-card-tags">
              ${isLocal && !phone && html`<span class="machine-interface">${t('settings.machines.interface')}</span>`}
              <${MachineStatus} machine=${machine} metric=${metric} loom=${loom} test=${test} />
              ${phone && version}
              ${!isLocal && html`<span class="tag" title=${machine.user ? t('machines.ssh.card_note') : t('machines.pair.card_note')}>${machine.user ? t('machines.link.ssh') : t('machines.link.paired')}</span>`}
            </div>
            <small class="mono machine-detail-addr">${[address, machine.os].filter(Boolean).join(' · ')}</small>
          </div>
        </div>
        <div class="machine-detail-controls">
          ${!phone && version}
          <div class="machine-actions">
            <${MachineTerminalButton} machine=${machine} />
            <${OverflowMenu} label=${t('settings.machines.more_actions')} items=${items} />
          </div>
        </div>
      </div>
    </header>
    ${resources}
    <div class="machine-detail-grid">
      <div class="machine-detail-col">
        <${FilesSection} machine=${machine} revision=${revision} />
        <${WorkingFolders} machine=${machine} onChange=${onChange} />
      </div>
      <div class="machine-detail-col">
        <${MachineConnection} machine=${machine} node=${loom.node} onChange=${onChange} />
        <${MachineTerminals} machine=${machine} terminals=${terminals} names=${names} />
      </div>
    </div>
  `;
}
