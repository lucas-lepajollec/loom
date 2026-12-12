// Réglages épurés Loom v2 : Général, Démarrage, Notifications, Autorisations,
// Diagnostic, Sécurité & Accès, À propos.
import { shortVersion } from '../../core/version.js';
import { HttpsSettings } from './https.js';
import { PolicySettings } from './policy.js';
import { DoctorSettings } from './doctor.js';
import { NotificationSettings, readNotificationSettings } from './notifications.js';
import { t, getLang, setLang } from '../../core/i18n.js';
import { openWelcome } from '../onboarding/welcome.js';
import { html, useState, useEffect, useRef, useStore } from '../../core/lib.js';
import { Icon } from '../../ui/icons.js';
import { Switch, Seg } from '../../ui/controls.js';
import { Modal, confirm, toast } from '../../ui/dialog.js';
import { get, post, authStatus, authAction } from '../../core/api.js';
import { PasswordForm } from '../../app/access.js';
import { copyText } from '../../ui/clipboard.js';
import { app, go, setTheme } from '../../core/state.js';
import { usePhone } from '../../core/viewport.js';
import { Line, Group } from './kit.js';
import { LoomUpdates } from './updates.js';
import { StartupSettings } from './startup.js';
import { ListPick } from '../../ui/listpick.js';
import { FolderPicker } from '../../ui/folder.js';

const SECTIONS = () => ([
  ['general', t('settings.page.general'), 'gear'],
  ['startup', t('startup.title'), 'power'],
  ['notifications', t('notify.title'), 'bell'],
  ['policy', t('policy.title'), 'lock'],
  ['doctor', t('doctor.title'), 'activity'],
  ['security', t('settings.page.securite_et_donnees'), 'lock'],
  ['about', t('settings.page.a_propos'), 'info'],
]);

function usePref() {
  const [p, setP] = useState(null);
  useEffect(() => { get('/api/prefs').then(r => setP(r.prefs || {})).catch(() => {}); }, []);
  const set = (k, v) => {
    const n = { ...p, [k]: v };
    setP(n);
    post('/api/prefs', { [k]: v });
    try { localStorage.setItem('loom-' + k.replace('_', '-'), v); } catch (_) {}
  };
  return [p, set];
}

const homePath = p => String(p || '').replace(/^\/home\/[^/]+/, '~');

function SecondBrainDialog({ current, onClose, onSaved }) {
  const [path, setPath] = useState(current || '');
  const [pick, setPick] = useState(false);
  const [busy, setBusy] = useState(false);
  const apply = async create => {
    setBusy(true);
    const r = await post('/api/files/root', { path, create }).catch(e => ({ ok: false, error: e.message }));
    setBusy(false);
    if (r.ok === false) return toast(r.error || t('files.failed'), 'err');
    toast(t('settings.brain.saved'));
    onSaved(r.root || path);
    onClose();
  };
  return html`<${Modal} title=${t('settings.brain.title')} sub=${t('settings.brain.folder_sub')} onClose=${busy ? undefined : onClose}
      foot=${html`<button class="btn" disabled=${busy} onClick=${onClose}>${t('ui.dialog.annuler')}</button>
        <button class="btn" disabled=${busy || !path.trim()} onClick=${() => apply(false)}>${t('files.use_folder')}</button>
        <button class="btn primary" disabled=${busy || !path.trim()} onClick=${() => apply(true)}>${t('files.create_folder')}</button>`}>
    <div class="sb-form">
      <div class="field-row">
        <input class="input mono" aria-label=${t('settings.brain.folder')} value=${path} placeholder="~/second-cerveau" onInput=${e => setPath(e.target.value)} />
        ${typeof FolderPicker === 'function' && html`<button type="button" class="btn sm" onClick=${() => setPick(true)}>${t('settings.brain.choose')}</button>`}
      </div>
    </div>
    ${pick && typeof FolderPicker === 'function' && html`<${FolderPicker} start=${path} onClose=${() => setPick(false)} onPick=${d => { setPick(false); setPath(d); }} />`}
  </${Modal}>`;
}

function SecondBrainGroup() {
  const [info, setInfo] = useState(null);
  const [editing, setEditing] = useState(false);
  useEffect(() => { get('/api/files/root').then(r => { if (r && typeof r.root === 'string') setInfo(r); }).catch(() => {}); }, []);
  const root = info?.root || '';
  return html`<${Group} title=${t('settings.brain.title')}>
    <${Line} label=${t('settings.brain.folder')} sub=${t('settings.brain.folder_sub')}>
      <button type="button" class="btn mono" aria-haspopup="dialog" onClick=${() => setEditing(true)}>
        <span class="trunc">${root ? homePath(root) : t('settings.brain.not_set')}</span>
        <${Icon} n="edit" />
      </button>
    </${Line}>
    ${editing && html`<${SecondBrainDialog} current=${root} onClose=${() => setEditing(false)} onSaved=${next => setInfo({ ...(info || {}), root: next, exists: true })} />`}
  </${Group}>`;
}

const themeLine = (theme, setPref) => html`<${Line} label=${t('settings.page.theme')}>
  <${Seg} size="sm" label=${t('settings.page.theme')} value=${theme} onChange=${value => { setTheme(value); setPref('theme', value); }}
    options=${[{ value: 'dark', label: t('settings.page.sombre') }, { value: 'light', label: t('settings.page.clair') }]} />
</${Line}>`;

const languageLine = () => html`<${Line} label=${t('settings.language.label')}>
  <${ListPick} class="sm" label=${t('settings.language.label')} value=${getLang()}
    options=${[{ value: 'fr', label: 'Français' }, { value: 'en', label: 'English' }]}
    onChange=${v => setLang(v).then(ok => { if (!ok) toast(t('settings.language.save_failed'), 'err'); }).catch(() => toast(t('settings.language.save_failed'), 'err'))} />
</${Line}>`;

function PushNotifications({ phone }) {
  const supported = window.isSecureContext && 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;
  const [checked, setChecked] = useState(null);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState(null);
  const running = useRef(false);
  const register = () => navigator.serviceWorker.register('/sw.js', { scope: '/' });
  useEffect(() => {
    if (!supported) return;
    let alive = true;
    register().then(r => r.pushManager.getSubscription()).then(s => { if (alive) setChecked(!!s); })
      .catch(() => { if (alive) setNote('settings.page.etat_des_notifications_inconnu_reessaie_en_rouvrant_ces_reglages'); });
    return () => { alive = false; };
  }, []);
  const toggle = async want => {
    if (!supported || running.current) return;
    running.current = true; setBusy(true);
    let created = null;
    try {
      if (want && await Notification.requestPermission() !== 'granted') {
        setNote('settings.page.notifications_bloquees_autorise_les_dans_les_reglages_du_navigate');
        return;
      }
      const reg = await register();
      let sub = await reg.pushManager.getSubscription();
      if (want) {
        if (!sub) {
          const r = await get('/api/push/key');
          if (!r.ok || !r.key) throw new Error();
          const b64 = (r.key + '='.repeat((4 - r.key.length % 4) % 4)).replace(/-/g, '+').replace(/_/g, '/');
          sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: Uint8Array.from(atob(b64), c => c.charCodeAt(0)) });
          created = sub;
        }
        const r = await post('/api/push/subscribe', sub.toJSON());
        if (!r.ok) throw new Error();
      } else if (sub) {
        const r = await post('/api/push/unsubscribe', { endpoint: sub.endpoint });
        if (!r.ok) throw new Error();
        await sub.unsubscribe().catch(() => {});
      }
      setChecked(want); setNote(null);
      toast(want ? t('settings.page.notifications_activees') : t('settings.page.notifications_desactivees'));
    } catch (_) {
      if (created) await created.unsubscribe().catch(() => {});
      setNote('settings.page.la_modification_des_notifications_a_echoue_reessaie');
      toast(t('settings.page.notifications_echec_de_la_modification'), 'err');
    } finally { running.current = false; setBusy(false); }
  };
  const tip = !window.isSecureContext ? t('settings.page.les_notifications_exigent_https_ou_une_adresse_locale_securisee')
    : !supported ? t('settings.page.ce_navigateur_ne_prend_pas_en_charge_les_notifications')
    : note ? t(note) : t('mobile.device_notifications_hint');
  const label = phone ? t('mobile.device_notifications') : t('settings.page.notifications');
  return html`<${Line} label=${label} tip=${!phone && tip} sub=${phone && tip}>
    <${Switch} label=${label} checked=${checked === true} disabled=${!supported || checked === null || busy} onChange=${toggle} />
  </${Line}>`;
}

function General({ phone }) {
  const theme = useStore(app, s => s.theme);
  const [, setPref] = usePref();
  return html`
    <${Group} title=${t('settings.page.apparence')}>
      ${!phone && themeLine(theme, setPref)}
      ${!phone && languageLine()}
      ${!phone && html`<${PushNotifications} />`}
    </${Group}>
    <${SecondBrainGroup} />
    <${LoomUpdates} />
  `;
}

function NetworkAccess() {
  const [web, setWeb] = useState(null);
  const [busy, setBusy] = useState(false);
  const load = () => get('/api/network/web').then(r => setWeb(r.status || null)).catch(() => setWeb(null));
  useEffect(() => { load(); }, []);
  const toggleWeb = async on => {
    if (on && web && !web.password_set) return toast(t('access.set_first'), 'err');
    if (on && !await confirm(t('settings.page.ouvrir_l_interface_au_reseau'), t('settings.page.loom_sera_accessible_depuis_les_autres_appareils_de_ton_reseau_pr'), { ok: t('settings.page.ouvrir') })) return;
    setBusy(true);
    const r = await post('/api/network/web', { exposed: on });
    setBusy(false);
    if (!r.ok) return toast(r.error || t('settings.page.reglage_impossible'), 'err');
    load();
  };
  const restart = async () => {
    const r = await post('/api/network/web', { restart: true });
    toast(r.message || t('settings.page.redemarrage_demande'), r.restarting ? '' : 'err');
  };
  return html`<${Group} title=${t('settings.page.acces_reseau')}>
    <${Line} label=${t('settings.page.interface_sur_le_reseau')} tip=${t('settings.page.mode_serveur_ouvre_loom_depuis_un_autre_appareil_loom_sur_une_vm')}>
      ${web ? html`<${Switch} checked=${web.exposed} disabled=${busy} label=${t('settings.page.interface_sur_le_reseau')} onChange=${toggleWeb} />` : html`<span class="state">…</span>`}
    </${Line}>
    ${web?.exposed && html`<${Line} label=${t('settings.page.adresse')}>${web.url ? html`<code class="mono">${web.url}</code><button class="btn sm" onClick=${async () => toast(await copyText(web.url) ? t('settings.page.adresse_copiee') : t('settings.page.copie_refusee'))}>${t('settings.page.copier')}</button>` : html`<span class="state">${t('settings.page.apres_redemarrage')}</span>`}</${Line}>`}
    ${web?.restart && html`<${Line} label=${t('settings.page.a_appliquer')}><span class="state">${t('settings.page.redemarrage_necessaire')}</span><button class="btn sm" onClick=${restart}>${t('settings.page.redemarrer_l_interface')}</button></${Line}>`}
  </${Group}>`;
}

function AccessSettings() {
  const [status, setStatus] = useState(null);
  const [editing, setEditing] = useState(false);
  const load = () => authStatus().then(setStatus).catch(() => setStatus(null));
  useEffect(() => { load(); }, []);
  const logout = async () => {
    try { await authAction('logout'); location.reload(); }
    catch (err) { toast(err.message, 'err'); }
  };
  return html`<${Group} title=${t('access.title')}>
    <${Line} label=${t('access.password')}>
      <span class="state">${status ? status.password_set ? t('access.configured') : t('access.not_set') : '…'}</span>
      ${status && html`<button class="btn sm" onClick=${() => setEditing(true)}>${status.password_set ? t('access.change') : t('access.set')}</button>`}
      ${status?.password_set && html`<button class="btn sm" onClick=${logout}>${t('access.sign_out')}</button>`}
    </${Line}>
    ${editing && html`<${PasswordForm} title=${status.password_set ? t('access.change') : t('access.set')} onClose=${() => setEditing(false)}
      mode=${status.password_set ? 'change' : 'setup'} onDone=${() => { setEditing(false); location.reload(); }} />`}
  </${Group}>`;
}

function Security() {
  return html`<${HttpsSettings} /><${AccessSettings} /><${NetworkAccess} />`;
}

function About() {
  const serverInfo = useStore(app, s => s.serverInfo);
  const [paths, setPaths] = useState(null);
  useEffect(() => { get('/api/paths').then(setPaths).catch(() => {}); }, []);
  return html`
    <${Group} title=${t('settings.page.loom')}>
      <${Line} label=${t('settings.page.version')}><span class="mono">${serverInfo?.version || '—'}</span></${Line}>
      <${Line} label=${t('welcome.about.label')}><button class="btn sm" onClick=${openWelcome}>${t('welcome.about.open')}</button></${Line}>
    </${Group}>
    <${LoomUpdates} />
    ${paths && html`<${Group} title=${t('settings.page.emplacements')}>
      ${[[t('settings.page.donnees'), paths.home], [t('settings.page.base'), paths.database], [t('files.title'), paths.files], ['Skills', paths.skills]]
        .filter(([, p]) => p)
        .map(([l, p]) => html`<${Line} key=${l} label=${l}><code class="mono path">${p}</code></${Line}>`)}
    </${Group}>`}
  `;
}

function PhoneSettings({ sections }) {
  const theme = useStore(app, s => s.theme);
  const version = useStore(app, s => s.serverInfo?.version);
  const [, setPref] = usePref();
  const [quiet, setQuiet] = useState(null);
  useEffect(() => {
    const controller = new AbortController();
    readNotificationSettings({ signal: controller.signal, retryAuth: false }).then(r => {
      if (r.ok && !controller.signal.aborted) setQuiet(r.config?.rules?.quiet_hours);
    }).catch(() => {});
    return () => controller.abort();
  }, []);
  const link = (id, value) => {
    const [, label] = sections.find(section => section[0] === id);
    return html`<a key=${id} href=${'#/settings/' + id} class="phone-link phone-setting-link">
      <span>${label}</span>${value && html`<small>${value}</small>`}<${Icon} n="right" />
    </a>`;
  };
  const quietLabel = quiet?.enabled && quiet.start && quiet.end && `${t('notify.quiet')} ${quiet.start} – ${quiet.end}`;
  return html`<div class="set-body settings-body phone-settings">
    <${Group}>${themeLine(theme, setPref)}${languageLine()}${link('general')}</${Group}>
    <${Group}><${PushNotifications} phone />${link('notifications', quietLabel)}</${Group}>
    <nav aria-label=${t('settings.page.reglages')}><${Group}>
      ${['startup', 'policy', 'security', 'doctor'].map(id => link(id))}
      ${link('about', shortVersion(version))}
    </${Group}></nav>
  </div>`;
}

export function SettingsPage({ route }) {
  const phone = usePhone();
  const sections = SECTIONS();
  const selected = sections.find(s => s[0] === route.sub);
  const sec = selected ? selected[0] : 'general';
  useEffect(() => {
    if (phone && route.sub && !selected) go('settings');
  }, [route.sub, phone]);
  const View = { general: General, startup: StartupSettings, notifications: NotificationSettings, policy: PolicySettings, doctor: DoctorSettings, security: Security, about: About }[sec];
  if (phone) return html`<div class="view page"><div class="page-in settings-page">
    ${selected && html`<h1 class="phone-management-title">${selected[1]}</h1>`}
    ${selected ? html`<div class="set-body settings-body" key=${sec}><${View} route=${route} phone /></div>`
      : html`<${PhoneSettings} sections=${sections} />`}
  </div></div>`;
  return html`<div class="view page"><div class="page-in">
    <div class="settings">
      <nav class="set-nav" aria-label=${t('settings.page.reglages')}><h1>${t('settings.page.reglages')}</h1>
        ${sections.map(([id, label, ico]) => html`<a key=${id} href=${'#/settings/' + id} aria-current=${id === sec ? 'page' : undefined}><${Icon} n=${ico} /><span>${label}</span></a>`)}
      </nav>
      <div class="set-body settings-body" key=${sec}><${View} route=${route} /></div>
    </div>
  </div></div>`;
}
