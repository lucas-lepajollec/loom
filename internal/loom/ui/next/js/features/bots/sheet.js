// Fiche d'un bot, à droite de la conversation, en quatre onglets : Fiche
// (identité, personnalité, canaux, droits sur les outils de Loom), Tâches
// (objectifs et tâches planifiées), Activité (ce qu'il fait, le temps passé,
// ses conversations récentes) et Synchro. Le bot reste maître de sa mémoire
// et de ses réglages : la fiche les montre, elle ne les copie pas.
import { html, useState, useEffect, useStore, cls } from '../../core/lib.js';
import { t } from '../../core/i18n.js';
import { Icon } from '../../ui/icons.js';
import { toast, confirm, Modal } from '../../ui/dialog.js';
import { Seg } from '../../ui/controls.js';
import { go } from '../../core/state.js';
import { duration } from '../conversation/turns.js';
import { ago } from '../agents/rail.js';
import { bots, refreshOverview, addTask, runJob, jobAction, createJob, deleteBot, refreshBots, loadSoul, saveSoul } from './store.js';
import { BotSync, LoomTools } from './sync.js';
import { sourceLabel, sessionTitle, BotFace } from './side.js';
import { BotDialog } from './edit.js';

const TASK_ORDER = { running: 0, ready: 1, todo: 1, triage: 1, review: 2, blocked: 3, scheduled: 3, done: 4 };
const taskState = s => ({ running: t('bots.task_running'), ready: t('bots.task_waiting'), todo: t('bots.task_waiting'), triage: t('bots.task_waiting'),
  review: t('bots.task_review'), blocked: t('bots.task_blocked'), scheduled: t('bots.task_scheduled'), done: t('bots.task_done') }[s] || s);
const spent = task => task.started ? ((task.completed || Date.now() / 1000) - task.started) * 1000 : 0;

function Section({ title, action, children }) {
  return html`<section class="bot-sec"><div class="bot-sec-h"><h3>${title}</h3><span class="grow"></span>${action}</div>${children}</section>`;
}

function Objectives({ bot, tasks, unlinked, onEdit }) {
  const [adding, setAdding] = useState(false);
  const [title, setTitle] = useState('');
  const [body, setBody] = useState('');
  const [busy, setBusy] = useState(false);
  const [open, setOpen] = useState('');
  if (unlinked) return html`<${Section} title=${t('bots.objectives')}>
    <p class="note">${t('bots.objectives_unlinked')}</p><button class="btn sm" onClick=${onEdit}>${t('bots.link_machine')}</button></${Section}>`;
  const list = [...tasks].sort((a, b) => (TASK_ORDER[a.status] ?? 2) - (TASK_ORDER[b.status] ?? 2) || b.created - a.created);
  const active = list.filter(x => x.status !== 'done');
  const done = list.filter(x => x.status === 'done').slice(0, 5);
  const submit = async () => {
    if (!title.trim()) return;
    setBusy(true);
    const r = await addTask(bot.id, title.trim(), body.trim());
    setBusy(false);
    if (!r?.ok) { toast(r?.error || t('bots.save_failed'), 'err'); return; }
    setTitle(''); setBody(''); setAdding(false);
    refreshOverview(bot.id);
  };
  const row = x => html`<div key=${x.id} class=${cls('bot-task', 'st-' + x.status, open === x.id && 'open')}>
    <button type="button" class="bot-task-h" aria-expanded=${String(open === x.id)} onClick=${() => setOpen(open === x.id ? '' : x.id)}>
      ${x.status === 'running' ? html`<span class="loom-pulse" aria-hidden="true"><i></i><i></i><i></i><i></i></span>` : html`<${Icon} n=${x.status === 'done' ? 'check' : x.status === 'blocked' ? 'alert' : 'right'} />`}
      <span class="bot-task-t">${x.title}</span>
      <small>${taskState(x.status)}${spent(x) > 0 ? ' · ' + duration(spent(x)) : ''}</small>
    </button>
    ${open === x.id && html`<div class="bot-task-b">
      ${x.body && html`<p>${x.body}</p>`}
      ${x.error && html`<p class="note warn">${x.error}</p>`}
      ${x.result && html`<p class="muted">${x.result}</p>`}
      ${x.session && html`<a class="btn sm" href=${'#/bots/' + encodeURIComponent(bot.id) + '/' + encodeURIComponent(x.session)}>${t('bots.open_work')}</a>`}
    </div>`}
  </div>`;
  return html`<${Section} title=${t('bots.objectives')} action=${!adding && html`<button class="btn sm" onClick=${() => setAdding(true)}><${Icon} n="plus" />${t('bots.objective_new')}</button>`}>
    ${adding && html`<div class="bot-task-new">
      <input class="input" value=${title} placeholder=${t('bots.objective_ph')} onInput=${e => setTitle(e.target.value)} onKeyDown=${e => e.key === 'Enter' && submit()} autofocus />
      <textarea class="input" rows="3" value=${body} placeholder=${t('bots.objective_body_ph')} onInput=${e => setBody(e.target.value)}></textarea>
      <p class="note">${t('bots.objective_hint')}</p>
      <div class="bot-row-actions"><button class="btn sm" onClick=${() => setAdding(false)}>${t('machines.edit.annuler')}</button><button class="btn sm primary" disabled=${busy || !title.trim()} onClick=${submit}>${t('bots.objective_give')}</button></div>
    </div>`}
    ${active.length ? html`<div class="bot-tasks">${active.map(row)}</div>` : !adding && html`<p class="note">${t('bots.objectives_empty')}</p>`}
    ${done.length > 0 && html`<div class="bot-tasks done">${done.map(row)}</div>`}
  </${Section}>`;
}

// Tâches planifiées du bot (cron de Hermes) : les lancer, les mettre en
// pause, les supprimer ou en ajouter une. Elles restent dans Hermes.
function Jobs({ bot, jobs }) {
  const [adding, setAdding] = useState(false);
  const [v, setV] = useState({ name: '', schedule: '', prompt: '' });
  const [busy, setBusy] = useState('');
  const act = async (j, action) => {
    if (action === 'delete' && !await confirm(t('bots.job_delete_title', { name: j.name }), t('bots.job_delete_text'), { danger: true, ok: t('bots.job_delete') })) return;
    setBusy(j.id);
    const r = action === 'run' ? await runJob(bot.id, j.id) : await jobAction(bot.id, j.id, action);
    setBusy('');
    if (!r?.ok) { toast(r?.error || t('bots.save_failed'), 'err'); return; }
    if (action === 'run') toast(t('bots.job_started'));
    refreshOverview(bot.id);
  };
  const submit = async () => {
    setBusy('new');
    const r = await createJob(bot.id, { name: v.name.trim(), schedule: v.schedule.trim(), prompt: v.prompt.trim() });
    setBusy('');
    if (!r?.ok) { toast(r?.error || t('bots.save_failed'), 'err'); return; }
    setV({ name: '', schedule: '', prompt: '' }); setAdding(false);
    refreshOverview(bot.id);
  };
  const ready = v.name.trim() && v.schedule.trim() && v.prompt.trim();
  return html`<${Section} title=${t('bots.jobs')} action=${!adding && html`<button class="btn sm" onClick=${() => setAdding(true)}><${Icon} n="plus" />${t('bots.job_new')}</button>`}>
    ${adding && html`<div class="bot-task-new">
      <input class="input" value=${v.name} placeholder=${t('bots.job_name_ph')} onInput=${e => setV({ ...v, name: e.target.value })} autofocus />
      <input class="input" value=${v.schedule} placeholder=${t('bots.job_schedule_ph')} onInput=${e => setV({ ...v, schedule: e.target.value })} />
      <textarea class="input" rows="3" value=${v.prompt} placeholder=${t('bots.job_prompt_ph')} onInput=${e => setV({ ...v, prompt: e.target.value })}></textarea>
      <p class="note">${t('bots.job_hint')}</p>
      <div class="bot-row-actions"><button class="btn sm" onClick=${() => setAdding(false)}>${t('machines.edit.annuler')}</button><button class="btn sm primary" disabled=${!ready || busy === 'new'} onClick=${submit}>${t('bots.job_add')}</button></div>
    </div>`}
    ${jobs.length ? html`<div class="bot-list">${jobs.map(j => html`<div key=${j.id} class="bot-li bot-job">
      <span class="bot-li-t">${j.name}</span><small>${j.paused ? t('bots.paused') : j.schedule}</small>
      <span class="bot-job-actions">
        <button class="icon-btn" disabled=${busy === j.id} aria-label=${t('bots.run')} title=${t('bots.run')} onClick=${() => act(j, 'run')}><${Icon} n="play" /></button>
        <button class="icon-btn" disabled=${busy === j.id} aria-label=${j.paused ? t('bots.job_resume') : t('bots.job_pause')} title=${j.paused ? t('bots.job_resume') : t('bots.job_pause')} onClick=${() => act(j, j.paused ? 'resume' : 'pause')}><${Icon} n=${j.paused ? 'refresh' : 'pause'} /></button>
        <button class="icon-btn" disabled=${busy === j.id} aria-label=${t('bots.job_delete')} title=${t('bots.job_delete')} onClick=${() => act(j, 'delete')}><${Icon} n="trash" /></button>
      </span></div>`)}</div>`
      : !adding && html`<p class="note">${t('bots.jobs_empty')}</p>`}
  </${Section}>`;
}

// La personnalité du bot (le SOUL.md de son profil Hermes), modifiée ici et
// enregistrée chez lui.
function SoulDialog({ bot, onClose }) {
  const [text, setText] = useState(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => { loadSoul(bot.id).then(r => { if (r?.ok) setText(r.text || ''); else { toast(r?.error || t('bots.save_failed'), 'err'); onClose(); } }); }, [bot.id]);
  const save = async () => {
    setBusy(true);
    const r = await saveSoul(bot.id, text);
    setBusy(false);
    if (!r?.ok) { toast(r?.error || t('bots.save_failed'), 'err'); return; }
    toast(t('bots.soul_saved')); onClose();
  };
  return html`<${Modal} wide title=${t('bots.soul_title', { name: bot.name })} sub=${t('bots.soul_sub')} onClose=${onClose}
    foot=${html`<button class="btn" onClick=${onClose}>${t('machines.edit.annuler')}</button><button class="btn primary" disabled=${busy || text === null} onClick=${save}>${t('bots.save')}</button>`}>
    ${text === null ? html`<div class="skeleton" style="height:240px"></div>`
      : html`<textarea class="input mono bot-soul" rows="18" value=${text} aria-label=${t('bots.soul')} onInput=${e => setText(e.target.value)}></textarea>`}
  </${Modal}>`;
}

export const TABS = ['profile', 'tasks', 'activity', 'sync'];
export const tabLabel = v => ({ profile: t('bots.tab_profile'), tasks: t('bots.tab_tasks'), activity: t('bots.tab_activity'), sync: t('bots.tab_sync') }[v]);

// La fiche du bot : dans le panneau à côté de la conversation (ses onglets en
// tête), ou en pleine page (page=true, l'onglet vient de l'adresse).
export function BotSheet({ bot, page, tab: shown }) {
  const ov = useStore(bots, s => s.overview[bot.id]);
  const [edit, setEdit] = useState(false);
  const [soul, setSoul] = useState(false);
  let [tab, setTab] = useState(() => { try { const v = localStorage.getItem('loom.bots.tab'); return TABS.includes(v) ? v : 'profile'; } catch (_) { return 'profile'; } });
  const pick = v => { setTab(v); try { localStorage.setItem('loom.bots.tab', v); } catch (_) {} };
  if (page) tab = shown;
  useEffect(() => {
    refreshOverview(bot.id);
    const id = setInterval(() => document.visibilityState === 'visible' && refreshOverview(bot.id), 20000);
    return () => clearInterval(id);
  }, [bot.id]);
  const st = ov?.status || bot.status || {};
  const kind = bots.get().kinds.find(k => k.id === bot.kind);
  const engine = (kind?.label || bot.kind).split(' ')[0];
  const machine = ov?.machine_name || bot.machine;
  const remove = async () => {
    if (!await confirm(t('bots.remove_title', { name: bot.name }), t('bots.remove_text'), { danger: true, ok: t('bots.remove') })) return;
    const r = await deleteBot(bot.id);
    if (!r?.ok) { toast(r?.error || t('bots.save_failed'), 'err'); return; }
    await refreshBots(); go('bots');
  };
  const time = ov?.time;
  const cur = ov?.current;
  return html`<div class=${cls('bot-sheet', page && 'bot-sheet-page')}>
    ${!page && html`<div class="bot-hero">
      <button type="button" class="bot-hero-ava" aria-label=${t('bots.avatar_change')} title=${t('bots.avatar_change')} onClick=${() => setEdit(true)}><${BotFace} b=${bot} size=${52} /></button>
      <div class="bot-hero-t"><h2>${bot.name}</h2>
        ${bot.role && html`<p>${bot.role}</p>`}
        <small class="muted">${[kind?.label, machine && t('bots.on_machine', { machine }), st.online ? t('bots.online') : t('bots.offline')].filter(Boolean).join(' · ')}</small></div>
    </div>
    <${Seg} value=${tab} label=${t('bots.sheet')} class="bot-tabs" options=${TABS.map(v => ({ value: v, label: tabLabel(v) }))} onChange=${pick} />`}

    ${tab === 'profile' && html`
      <${Section} title=${t('bots.identity')}>
        <div class="bot-list">
          <div class="bot-li"><span class="bot-li-t">${t('bots.kind')}</span><small>${[kind?.label, st.version].filter(Boolean).join(' ')}</small></div>
          ${machine && html`<div class="bot-li"><span class="bot-li-t">${t('bots.machine')}</span><small>${machine}${bot.profile && bot.profile !== 'default' ? ' · ' + bot.profile : ''}</small></div>`}
          ${st.model && html`<div class="bot-li"><span class="bot-li-t">${t('bots.model_label')}</span><small>${st.model}</small></div>`}
          ${bot.machine && html`<div class="bot-li"><span class="bot-li-t">${t('bots.soul')}</span><small>SOUL.md</small><button class="btn sm" onClick=${() => setSoul(true)}>${t('bots.edit')}</button></div>`}
        </div>
      </${Section}>
      <${Section} title=${t('bots.channels')}>
        <div class="bot-list">
          <div class="bot-li"><span class="bot-li-t">Loom</span><small>${st.online ? t('bots.connected') : t('bots.offline')}</small></div>
          ${(st.channels || []).map(c => html`<div key=${c.name} class="bot-li"><span class="bot-li-t">${c.name.charAt(0).toUpperCase() + c.name.slice(1)}</span><small>${c.state === 'connected' ? t('bots.connected') : c.state}</small></div>`)}
          ${ov?.skills > 0 && html`<div class="bot-li"><span class="bot-li-t">${t('bots.skills')}</span><small>${ov.skills}</small></div>`}
        </div>
      </${Section}>
      ${bot.machine && html`<${LoomTools} bot=${bot} />`}
      <p class="note">${t('bots.memory_note_engine', { engine })}</p>
      <div class="bot-row-actions end"><button class="btn sm" onClick=${() => setEdit(true)}><${Icon} n="edit" />${t('bots.edit')}</button><button class="btn sm danger" onClick=${remove}><${Icon} n="trash" />${t('bots.remove')}</button></div>`}

    ${tab === 'tasks' && html`
      ${ov ? html`<${Objectives} bot=${bot} tasks=${ov.tasks || []} unlinked=${ov.unlinked} onEdit=${() => setEdit(true)} />` : html`<div class="skeleton" style="height:16px;width:70%"></div>`}
      ${ov && html`<${Jobs} bot=${bot} jobs=${ov.jobs || []} />`}`}

    ${tab === 'activity' && html`
      <${Section} title=${t('bots.now')}>
        ${!ov ? html`<div class="skeleton" style="height:16px;width:70%"></div>`
          : !st.online ? html`<p class="note warn">${st.error || t('bots.offline_hint')}</p>`
          : st.active_runs > 0 ? html`<div class="bot-now live"><span class="loom-pulse" aria-hidden="true"><i></i><i></i><i></i><i></i></span>
              <span><b class="shimmer-text">${cur ? sessionTitle(cur) : t('bots.working')}</b>${cur && html`<small>${sourceLabel(cur.source)} · ${t('bots.since', { time: duration(Date.now() - cur.started * 1000) })}</small>`}</span></div>`
          : html`<div class="bot-now"><${Icon} n="pulse" /><span><b>${t('bots.idle')}</b>${ov.recent?.[0] && html`<small>${t('bots.last_seen', { when: ago(ov.recent[0].last_active * 1000) })}</small>`}</span></div>`}
      </${Section}>
      ${time && html`<${Section} title=${t('bots.time')}>
        <div class="bot-stats">
          <div><b>${duration(time.today * 1000)}</b><small>${t('bots.today')}</small></div>
          <div><b>${duration(time.week * 1000)}</b><small>${t('bots.week')}</small></div>
          <div><b>${time.sessions_week}</b><small>${t('bots.conversations')}</small></div>
          <div><b>${time.tools_week}</b><small>${t('bots.tool_calls')}</small></div>
        </div>
      </${Section}>`}
      ${ov?.recent?.length > 0 && html`<${Section} title=${t('bots.recent')}>
        <div class="bot-list">${ov.recent.map(s => html`<a key=${s.id} class="bot-li" href=${'#/bots/' + encodeURIComponent(bot.id) + '/' + encodeURIComponent(s.id)}>
          <span class="bot-li-t">${sessionTitle(s)}</span><small>${sourceLabel(s.source)}${s.tools ? ' · ' + (s.tools === 1 ? t('bots.one_tool') : t('bots.n_tools', { n: s.tools })) : ''} · ${ago(s.last_active * 1000)}</small></a>`)}</div>
      </${Section}>`}`}

    ${tab === 'sync' && html`<${BotSync} bot=${bot} />`}

    ${edit && html`<${BotDialog} bot=${bot} onClose=${() => setEdit(false)} />`}
    ${soul && html`<${SoulDialog} bot=${bot} onClose=${() => setSoul(false)} />`}
  </div>`;
}
