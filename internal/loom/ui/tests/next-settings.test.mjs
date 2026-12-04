import { validData, shapePatch } from '../next/js/core/shape.js';
import { french } from './i18n-fixture.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import htm from '../next/vendor/htm.mjs';
import { Config } from '../next/js/features/inspector/config.js';

// Exécute les composants réels avec des hooks déterministes et des API simulées.
// Aucun socket, secret réel, service système ni permission navigateur.
// Les briques Line/Group vivent dans kit.js : chargées avec la page.
const settings = fs.readFileSync(new URL('../next/js/features/settings/kit.js', import.meta.url), 'utf8')
  + fs.readFileSync(new URL('../next/js/features/settings/page.js', import.meta.url), 'utf8');
const local = fs.readFileSync(new URL('../next/js/features/local/page.js', import.meta.url), 'utf8');
const enginePage = fs.readFileSync(new URL('../next/js/features/engines/page.js', import.meta.url), 'utf8');
const inventory = fs.readFileSync(new URL('../next/js/features/engines/inventory.js', import.meta.url), 'utf8');
const api = fs.readFileSync(new URL('../next/js/features/settings/kit.js', import.meta.url), 'utf8')
  + fs.readFileSync(new URL('../next/js/features/settings/api.js', import.meta.url), 'utf8');
const vnode = (type, props, ...children) => ({ type, props: { ...props, children } });
const html = htm.bind(vnode);
const flatten = tree => Array.isArray(tree) ? tree.flatMap(flatten) : tree && typeof tree === 'object'
  ? [tree, ...flatten(tree.props?.children), ...flatten(tree.props?.foot)] : [];
const textOf = tree => Array.isArray(tree) ? tree.map(textOf).join('') : tree && typeof tree === 'object'
  ? textOf(tree.props?.children) + textOf(tree.props?.foot) : typeof tree === 'string' ? tree : '';
const button = (tree, label) => flatten(tree).find(n => n.type === 'button' && textOf(n) === label);
const nodes = (tree, type) => flatten(tree).filter(n => n.type === type);
const settle = async () => { for (let i = 0; i < 5; i++) await new Promise(resolve => setImmediate(resolve)); };

function harness(source, view, overrides = {}) {
  const slots = [], effects = [], posts = [], notices = [], confirmations = [], refreshed = [];
  let cursor = 0, tree, currentProps = {};
  const data = {
    '/api/apikey': { set: false, required: false },
    '/api/mem/health': { encrypted: false, fully: false, locked: false, vault_copies: 0 },
    '/api/memory': { mode: 'off' },
    '/api/mem/snapshots': { ok: true, snapshots: [] },
  };
  const env = {
    t: french, tSource: s => s, locale: () => 'fr-FR', getLang: () => 'fr', KIND_LABEL: {},
    html, Config, cls: (...s) => s.filter(Boolean).join(' '), fmtBytes: b => b + ' octets',
    Switch: 'Switch', Tip: 'Tip', Modal: 'Modal', Seg: 'Seg', Icon: 'Icon', Menu: 'Menu', ListPick: 'ListPick', shortVersion: v => String(v || ''),
    Logo: 'Logo', Drawer: 'Drawer', ParamsEditor: 'ParamsEditor', Tabs: 'Tabs', Empty: 'Empty', Hub: 'Hub', StartupSettings: 'StartupSettings', HttpsSettings: 'HttpsSettings', NotificationSettings: 'NotificationSettings', PolicySettings: 'PolicySettings', AgentAccess: 'AgentAccess', DoctorSettings: 'DoctorSettings', HarnessHistory: 'HarnessHistory', Lifecycle: 'Lifecycle',
    inspectTrigger: () => ({}), baseName: p => (p || '').split('/').pop(),
    useState(initial) {
      const i = cursor++;
      if (!(i in slots)) slots[i] = typeof initial === 'function' ? initial() : initial;
      return [slots[i], v => { slots[i] = typeof v === 'function' ? v(slots[i]) : v; }];
    },
    useRef(initial) { const i = cursor++; return slots[i] ||= { current: initial }; },
    useEffect(fn, deps) {
      const i = cursor++, old = slots[i];
      if (!old || deps.some((v, j) => !Object.is(v, old[j]))) { slots[i] = deps; effects.push(fn); }
    },
    useStore: (_store, select) => select(env.state), usePhone: () => false,
    state: { status: null, models: [], presets: [] }, app: { get: () => ({}), set: () => {} },
    vendorOf: () => 'Autres', Logo: 'Logo', Modal: 'Modal',
    navigator: { userAgent: 'Synthetic browser' }, window: { isSecureContext: false },
    Notification: { permission: 'default' }, atob, Uint8Array,
    get: async url => data[url],
    post: async (...args) => { posts.push(args); return { ok: true }; },
    toast: (...args) => notices.push(args),
    confirm: async (...args) => { confirmations.push(args); return env.accept; }, accept: true,
    refreshLibrary: async () => refreshed.push('library'), refreshStatus: () => refreshed.push('status'), refreshNav: () => refreshed.push('nav'),
    setTimeout: () => {}, prompt: async () => null, go: () => {},
    liveSource: async () => env.src,
    ...overrides,
  };
  vm.runInNewContext(source.replace(/^import .*;\n/gm, '').replace(/^export /gm, '') + '\nglobalThis.view = ' + view + ';', env);
  const render = (props = currentProps) => { currentProps = props; cursor = 0; tree = env.view(props); effects.splice(0).forEach(fn => fn()); return tree; };
  return { env, data, posts, notices, confirmations, refreshed, render, async ready(props) { render(props); await settle(); return render(props); } };
}

function health(h, value) { h.data['/api/mem/health'] = value; }
const encrypted = locked => ({ encrypted: true, fully: true, locked, vault_copies: 3 });

test('vault unlock accepts a masked password or recovery secret, then exposes lock/decrypt/addkey', async () => {
  for (const secret of ['synthetic-password', 'SYNTHETIC-RECOVERY']) {
    const h = harness(settings, 'Security'); health(h, encrypted(true));
    button(await h.ready(), 'Déverrouiller').props.onClick();
    const form = flatten(h.render()).find(n => n.type?.name === 'SecretDialog');
    assert.match(form.props.tip, /Mot de passe ou clé de récupération/);
    h.env.post = async (...args) => { h.posts.push(args); health(h, encrypted(false)); return { ok: true }; };
    await form.props.onSubmit(secret);
    assert.equal(h.posts[0][0], '/api/mem/unlock');
    assert.equal(h.posts[0][1].secret, secret);
    assert.equal(h.posts[0][2].retryAuth, false);
    const open = h.render();
    for (const label of ['Verrouiller', 'Déchiffrer', 'Ajouter une clé']) assert.ok(button(open, label));
    assert.ok(!JSON.stringify(h.notices).includes(secret));
    assert.ok(!textOf(open).includes(secret));
  }
  const s = harness(settings, 'SecretDialog');
  let submitted;
  const props = { title: 'Secret', onSubmit: v => submitted = v };
  assert.equal(nodes(s.render(props), 'input')[0].props.type, 'password');
  nodes(s.render(props), 'input')[0].props.onInput({ target: { value: 'synthetic-password' } });
  button(s.render(props), 'Continuer').props.onClick();
  assert.equal(submitted, 'synthetic-password');
  assert.equal(nodes(s.render(props), 'input')[0].props.value, '');
});

test('encryption shows recovery only in its one-time modal and discards it on close', async () => {
  const h = harness(settings, 'Security');
  button(await h.ready(), 'Activer').props.onClick();
  const form = flatten(h.render()).find(n => n.type?.name === 'SecretDialog');
  h.env.post = async (...args) => { h.posts.push(args); health(h, encrypted(false)); return { ok: true, recovery: 'SYNTHETIC-ONCE' }; };
  await form.props.onSubmit('synthetic-password');
  assert.equal(h.posts[0][0], '/api/mem/encrypt');
  assert.equal(h.posts[0][1].password, 'synthetic-password');
  assert.equal(h.confirmations.length, 1);
  assert.equal(h.confirmations[0][0], 'Clé de récupération');
  assert.match(h.confirmations[0][1], /SYNTHETIC-ONCE/);
  assert.ok(!JSON.stringify(h.notices).includes('SYNTHETIC-ONCE'));
  assert.ok(!textOf(h.render()).includes('SYNTHETIC-ONCE'));
  button(h.render(), 'Actualiser').props.onClick(); await settle(); h.render();
  assert.equal(h.confirmations.length, 1, 'health refresh cannot redisplay recovery');
});

test('lock/addkey payloads, failed unlock, partial encryption and lost flag remain honest', async () => {
  const h = harness(settings, 'Security'); health(h, encrypted(false));
  button(await h.ready(), 'Ajouter une clé').props.onClick();
  await flatten(h.render()).find(n => n.type?.name === 'SecretDialog').props.onSubmit('synthetic-wrap');
  assert.equal(h.posts[0][0], '/api/mem/addkey'); assert.equal(h.posts[0][1].secret, 'synthetic-wrap');
  h.env.post = async (...args) => { h.posts.push(args); health(h, encrypted(true)); return { ok: true }; };
  await button(h.render(), 'Verrouiller').props.onClick();
  assert.equal(h.posts[1][0], '/api/mem/lock'); assert.ok(button(h.render(), 'Déverrouiller'));
  h.env.post = async () => ({ ok: false, status: 401, error: 'synthetic-secret-echo' });
  button(h.render(), 'Déverrouiller').props.onClick();
  await flatten(h.render()).find(n => n.type?.name === 'SecretDialog').props.onSubmit('bad-secret');
  assert.ok(button(h.render(), 'Déverrouiller')); assert.ok(!button(h.render(), 'Déchiffrer'));
  assert.ok(!JSON.stringify(h.notices).includes('synthetic-secret-echo'));
  for (const mem of [{ ...encrypted(false), fully: false }, { encrypted: false, locked: false, vault_copies: 2 }]) {
    const p = harness(settings, 'Security'); health(p, mem);
    const t = await p.ready(); assert.ok(button(t, 'Déverrouiller')); assert.ok(!button(t, 'Activer'));
    assert.ok(!nodes(t, 'span').some(n => n.props.class === 'tag green'));
  }
});

test('decrypt and snapshot restore require consent; restore uses id and refreshes state', async () => {
  const h = harness(settings, 'Security'); health(h, encrypted(false));
  h.data['/api/mem/snapshots'].snapshots = [{ id: 'synthetic-snapshot', when: '2026-09-30T10:00:00Z', pages: 3 }];
  let t = await h.ready(); assert.match(textOf(t), /Taille inconnue/);
  h.env.accept = false;
  await button(t, 'Déchiffrer').props.onClick(); await button(h.render(), 'Restaurer').props.onClick();
  assert.equal(h.posts.length, 0);
  h.env.accept = true;
  await button(h.render(), 'Déchiffrer').props.onClick();
  await button(h.render(), 'Restaurer').props.onClick();
  assert.equal(h.posts[0][0], '/api/mem/decrypt');
  assert.equal(h.posts[1][0], '/api/mem/snapshots'); assert.equal(h.posts[1][1].id, 'synthetic-snapshot');
  assert.ok(h.confirmations.every(c => c[2].danger));
  assert.ok(h.refreshed.includes('library'));
  const failed = harness(settings, 'Security', { get: async () => { throw new Error(); } });
  assert.match(textOf(await failed.ready()), /État inconnu/); assert.ok(!button(failed.render(), 'Activer'));
});

function pushFixture() {
  let sub = null;
  const events = [], manager = {
    getSubscription: async () => sub,
    subscribe: async opts => { events.push(['subscribe', opts]); sub = { endpoint: 'https://push.invalid/synthetic', toJSON: () => ({ endpoint: sub.endpoint, keys: { auth: 'synthetic' } }), unsubscribe: async () => { events.push(['unsubscribe']); sub = null; return true; } }; return sub; },
  };
  const h = harness(settings, 'PushNotifications', {
    window: { isSecureContext: true, PushManager: {}, Notification: {} },
    navigator: { userAgent: 'Synthetic browser', serviceWorker: { register: async (...args) => { events.push(['register', ...args]); return { pushManager: manager }; } } },
    Notification: { permission: 'default', requestPermission: async () => { events.push(['permission']); return 'granted'; } },
    get: async () => ({ ok: true, key: 'AQID-_8' }),
  });
  return { h, events };
}

test('push uses user permission, root service worker, VAPID bytes and subscription/unsubscription payloads', async () => {
  const { h, events } = pushFixture();
  await h.ready(); assert.ok(!events.some(e => e[0] === 'permission'));
  events.length = 0;
  await nodes(h.render(), 'Switch')[0].props.onChange(true);
  assert.equal(events[0][0], 'permission');
  assert.equal(events[1][1], '/sw.js'); assert.equal(events[1][2].scope, '/');
  const opts = events.find(e => e[0] === 'subscribe')[1];
  assert.equal(opts.userVisibleOnly, true); assert.deepEqual([...opts.applicationServerKey], [1, 2, 3, 251, 255]);
  assert.equal(h.posts[0][0], '/api/push/subscribe'); assert.equal(h.posts[0][1].keys.auth, 'synthetic');
  assert.equal(nodes(h.render(), 'Switch')[0].props.checked, true);
  await nodes(h.render(), 'Switch')[0].props.onChange(false);
  assert.equal(h.posts[1][0], '/api/push/unsubscribe'); assert.match(h.posts[1][1].endpoint, /synthetic/);
  assert.equal(nodes(h.render(), 'Switch')[0].props.checked, false);
});

test('unsupported/insecure push is disabled; permission and registration failures never claim success', async () => {
  for (const window of [{ isSecureContext: false }, { isSecureContext: true }]) {
    const h = harness(settings, 'PushNotifications', { window });
    const t = await h.ready(); assert.equal(nodes(t, 'Switch')[0].props.disabled, true);
    assert.ok(flatten(t).find(n => n.type?.name === 'Line').props.tip); assert.equal(h.posts.length, 0);
  }
  const { h, events } = pushFixture(); await h.ready();
  h.env.Notification.requestPermission = async () => 'denied';
  await nodes(h.render(), 'Switch')[0].props.onChange(true);
  assert.equal(h.posts.length, 0); assert.equal(nodes(h.render(), 'Switch')[0].props.checked, false);
  h.env.Notification.requestPermission = async () => 'granted';
  h.env.post = async () => ({ ok: false });
  await nodes(h.render(), 'Switch')[0].props.onChange(true);
  assert.ok(events.some(e => e[0] === 'unsubscribe'));
  assert.equal(nodes(h.render(), 'Switch')[0].props.checked, false);
  assert.ok(h.notices.every(n => !n[0].includes('activées')));
});

const gpu = [{ id: 'Vulkan0', name: 'GPU A', total_mib: 0 }, { id: 'Vulkan1', name: 'GPU B', total_mib: 8192 }];
function gpuHarness(presetId = 'preset') {
  const h = harness(settings, 'GpuDevices');
  h.env.src = { model: '/synthetic.gguf', presetId, presetName: 'Synthetic', base: 'MODEL=/synthetic.gguf\nBIN=/synthetic/llama-server\nEXTRA_ARGS="--jinja --tensor-split 0.5,0.5"\n' };
  h.env.post = async (...args) => { h.posts.push(args); return args[0] === '/api/backends/devices' ? { ok: true, devices: gpu } : { ok: true }; };
  return h;
}

test('GPU selection saves the preset or remembered model, preserves other flags and applies exact backend ids', async () => {
  for (const presetId of ['preset', '']) {
    const h = gpuHarness(presetId); await h.ready({ bin: '/fallback/llama-server' });
    assert.equal(h.posts[0][1].bin, '/synthetic/llama-server');
    assert.match(textOf(h.render()), /Mémoire inconnue/);
    await nodes(h.render(), 'Switch')[0].props.onChange(false);
    const save = h.posts[1];
    assert.equal(save[0], presetId ? '/api/preset/save' : '/api/naked/remember');
    const cfg = new Config(save[1].content);
    assert.equal(cfg.arg('--device'), 'Vulkan1'); assert.equal(cfg.arg('--tensor-split'), ''); assert.ok(cfg.has('--jinja'));
    assert.equal(h.posts[2][0], '/api/apply'); assert.equal(h.posts[2][1].preset_id, presetId);
    h.env.src = { ...h.env.src, base: cfg.text };
    await nodes(h.render(), 'Switch')[0].props.onChange(true);
    assert.equal(new Config(h.posts[3][1].content).arg('--device'), '', 'all devices removes the constraint');
    assert.ok(h.refreshed.includes('library'));
  }
});

test('unknown/single GPU stays read-only; last device and cancelled choice never save', async () => {
  for (const devices of [null, [], [gpu[0]]]) {
    const h = gpuHarness(); h.env.post = async () => ({ ok: !!devices, devices });
    assert.equal(nodes(await h.ready(), 'Switch').length, 0);
  }
  const h = gpuHarness(); h.env.src.base += 'EXTRA=keep\n'; h.env.src.base = new Config(h.env.src.base).setArg('--device', 'Vulkan1').text;
  await h.ready();
  await nodes(h.render(), 'Switch')[1].props.onChange(false);
  assert.equal(h.posts.length, 1);
  h.env.accept = false; await nodes(h.render(), 'Switch')[0].props.onChange(true); assert.equal(h.posts.length, 1);
  h.env.src.base = new Config(h.env.src.base).setArg('--device', 'Unknown9').text;
  const u = gpuHarness(); u.env.src = h.env.src;
  assert.equal(nodes(await u.ready(), 'Switch').length, 0); assert.match(textOf(u.render()), /Choix inconnu/);
});

test('preset moves preserve the complete filtered catalog, boundaries and failed saves', async () => {
  const actions = (tree, label) => flatten(tree).filter(n => n.type?.name === 'RowMenu')
    .flatMap(n => n.props.items).filter(item => item.label === label);
  const h = harness(local, 'Library', { linkedEngineActive: () => false, loadLinks: async () => ({ links: [] }), buildName: () => 'llama.cpp' });
  h.env.state.presets = ['a', 'b', 'c'].map(id => ({ id, name: id }));
  let t = await h.ready();
  assert.equal(actions(t, 'Monter')[0].disabled, true);
  assert.equal(actions(t, 'Descendre').at(-1).disabled, true);
  nodes(t, 'input')[0].props.onInput({ target: { value: 'b' } });
  t = h.render(); assert.equal(actions(t, 'Monter').length, 1);
  await actions(t, 'Monter')[0].run();
  assert.equal(h.posts[0][0], '/api/presets/order'); assert.deepEqual([...h.posts[0][1].ids], ['b', 'a', 'c']);
  const refreshes = h.refreshed.length;
  h.env.post = async () => ({ ok: false }); await actions(h.render(), 'Descendre')[0].run();
  assert.equal(h.refreshed.length, refreshes); assert.ok(h.notices.at(-1)[0].includes('non enregistré'));
});

test('vault 401 skips API authentication retry; ordinary API requests retain it', async () => {
  const source = fs.readFileSync(new URL('../next/js/core/api.js', import.meta.url), 'utf8');
  const calls = [], asks = [];
  const removed = [];
  const env = { validData, clearObservations() {}, t: french, localStorage: { getItem: () => 'synthetic-access', removeItem: key => removed.push(key) }, AbortController,
    setTimeout: () => 1, clearTimeout() {},
    ask: async spec => { asks.push(spec); return 'synthetic-new-access'; },
    fetch: async (url, opts) => {
      calls.push([url, opts]);
      if (url === '/api/auth/status') return { status: 200, ok: true, json: async () => ({ password_set: true }) };
      if (url === '/api/auth/login') return { status: 200, ok: true, json: async () => ({ ok: true }) };
      return { status: 401, ok: false, json: async () => ({ ok: false }) };
    },
  };
  vm.runInNewContext(source.replace(/^import .*;\n/gm, '').replace(/^export /gm, '') + '\nglobalThis.api = {post};', env);
  await env.api.post('/api/mem/unlock', { secret: 'synthetic-secret' }, { retryAuth: false });
  assert.equal(asks.length, 0); assert.equal(calls.length, 1);
  assert.equal(calls[0][1].headers.Authorization, 'Bearer synthetic-access');
  assert.ok(!('retryAuth' in calls[0][1]));
  await env.api.post('/api/other', {});
  assert.equal(asks.length, 1); assert.equal(calls.length, 5);
  assert.equal(asks[0].input.type, 'password');
  assert.equal(calls[3][0], '/api/auth/login');
  assert.equal(JSON.parse(calls[3][1].body).password, 'synthetic-new-access');
  assert.ok(!('Authorization' in calls[4][1].headers));
  assert.ok(removed.includes('loom.key'));
});

test('language selector applies immediately and preserves a system prompt draft', async () => {
  let lang = 'fr'; const choices = [];
  const dictionaries = { fr: (await import('../next/js/i18n/fr.js')).default, en: (await import('../next/js/i18n/en.js')).default };
  const h = harness(settings, 'General', {
    t: key => dictionaries[lang][key], getLang: () => lang,
    setLang: async value => { lang = value; choices.push(value); return true; },
    get: async url => url === '/api/prefs' ? { prefs: { lang: 'fr' } } : url === '/api/sysprompt' ? { text: 'Original prompt' } : { compact: true },
    state: { theme: 'dark' },
  });
  let tree = await h.ready();
  assert.equal(nodes(tree, 'ListPick')[0].props.value, 'fr');
  assert.deepEqual(Array.from(nodes(tree, 'ListPick')[0].props.options, o => o.label), ['Français', 'English']);
  nodes(tree, 'textarea')[0].props.onInput({ target: { value: 'Unsaved prompt' } });
  await nodes(h.render(), 'ListPick')[0].props.onChange('en');
  tree = h.render();
  assert.equal(nodes(tree, 'ListPick')[0].props.value, 'en');
  assert.equal(nodes(tree, 'textarea')[0].props.value, 'Unsaved prompt');
  assert.ok(button(tree, 'Save'));
  assert.deepEqual(choices, ['en']);
  const switchNode = nodes(tree, 'Switch').find(n => n.props.checked === false);
  await switchNode.props.onChange(true);
  assert.deepEqual(Object.keys(h.posts.at(-1)[1]), ['hide_reasoning']);
});

const updates = fs.readFileSync(new URL('../next/js/features/settings/kit.js', import.meta.url), 'utf8')
  + fs.readFileSync(new URL('../next/js/features/settings/updates.js', import.meta.url), 'utf8');

test('Loom update checks official releases, requires consent and sends reviewed version', async () => {
  const h = harness(updates, 'LoomUpdates', { location: { reload() {} } });
  h.data['/api/update'] = { current: '0.1.1', latest: '0.1.2', available: true, can_apply: true };
  await button(h.render(), 'Vérifier').props.onClick();
  assert.ok(textOf(h.render()).includes('0.1.2'));
  h.env.accept = false;
  await button(h.render(), 'Installer la mise à jour').props.onClick();
  assert.equal(h.posts.length, 0);
  h.env.accept = true;
  h.env.post = async (...args) => { h.posts.push(args); return { ok: true, version: '0.1.2', restarting: false, restart: 'Restart manually' }; };
  await button(h.render(), 'Installer la mise à jour').props.onClick();
  assert.equal(h.posts[0][0], '/api/update/apply');
  assert.equal(h.posts[0][1].version, '0.1.2');
  assert.equal(h.posts[0][2].timeout, 8 * 60 * 1000);
  assert.ok(textOf(h.render()).includes('Redémarre Loom'));
});

test('Loom update failures are not shown as up to date; blocked installations explain setup', async () => {
  const h = harness(updates, 'LoomUpdates');
  h.data['/api/update'] = { error: 'GitHub unavailable' };
  await button(h.render(), 'Vérifier').props.onClick();
  assert.ok(textOf(h.render()).includes('GitHub unavailable'));
  assert.ok(!textOf(h.render()).includes('À jour'));
  h.data['/api/update'] = { latest: '0.1.2', available: true, can_apply: false, apply_reason: 'One-time setup required' };
  await button(h.render(), 'Vérifier').props.onClick();
  assert.equal(button(h.render(), 'Installer la mise à jour').props.disabled, true);
  assert.ok(textOf(h.render()).includes('One-time setup required'));
  h.data['/api/update'].can_apply = true;
  await button(h.render(), 'Vérifier').props.onClick();
  h.env.post = async () => ({ ok: false, error: 'Checksum failed' });
  await button(h.render(), 'Installer la mise à jour').props.onClick();
  assert.ok(textOf(h.render()).includes('Checksum failed'));
  assert.ok(!textOf(h.render()).includes('Mise à jour installée'));
});

test('reconnect accepts only the new running version, with bounded failures', async () => {
  const env = {};
  vm.runInNewContext(updates.replace(/^import .*;\n/gm, '').replace(/^export /gm, '') + '\nglobalThis.wait = waitForUpdatedVersion;', env);
  let reads = 0;
  assert.equal(await env.wait('0.1.2', async () => ({ version: ++reads === 3 ? '0.1.2' : '0.1.1' }), async () => {}), true);
  assert.equal(reads, 3);
  reads = 0;
  assert.equal(await env.wait('0.1.2', async () => { reads++; throw new Error('offline'); }, async () => {}), false);
  assert.equal(reads, 30);
  assert.equal(await env.wait('0.1.2', async () => { throw new Error('should not read'); }, async () => {}, () => false), false);
});

const machines = fs.readFileSync(new URL('../next/js/features/machines/edit.js', import.meta.url), 'utf8');
test('SSH machine can finish with no harnesses, including editing a machine without a harness list', async () => {
  for (const editing of [false, true]) {
    let closed;
    const checked = { ok: true, machine: { id: 'gpu', hostname: 'GPU', host: 'fixture', os: 'Linux', home: '/home/fixture' }, offers: [
      { id: 'codex', installed: true, ready: true, name: 'Codex' },
      { id: 'claude-code', installed: true, ready: true, name: 'Claude Code' },
    ] };
    const h = harness(machines, 'MachineDialog', {
      refreshWorkspace: async () => {}, copyText: async () => true,
      post: async (url, body) => { h.posts.push([url, body]); return body.check_only ? checked : { ok: true, machine: { ...body.machine, harnesses: [] } }; },
    });
    h.data['/api/machines'] = { ok: true, setup: 'synthetic setup' };
    const props = { machine: editing ? { id: 'gpu', name: 'GPU', host: 'fixture', user: 'fixture' } : null, onClose: value => closed = value };
    let tree = await h.ready(props);
    if (!editing) {
      const inputs = nodes(tree, 'input');
      inputs[1].props.onInput({ target: { value: 'fixture' } }); tree = h.render();
      nodes(tree, 'input')[2].props.onInput({ target: { value: 'fixture' } }); tree = h.render();
    }
    assert.equal(button(tree, 'Tester la connexion').props.disabled, false);
    await button(tree, 'Tester la connexion').props.onClick(); tree = h.render();
    for (;;) {
      const selected = nodes(tree, 'input').find(n => n.props.type === 'checkbox' && n.props.checked);
      if (!selected) break;
      selected.props.onChange(); tree = h.render();
    }
    const save = button(tree, 'Enregistrer la machine');
    assert.equal(save.props.disabled, false);
    await save.props.onClick();
    assert.equal(h.posts.at(-1)[0], '/api/machines');
    assert.equal('harnesses' in h.posts.at(-1)[1], false);
    assert.equal(closed.id, editing ? 'gpu' : '');
  }
});

test('node updates target only the node and warn about stopping engines', async () => {
  const h = harness(updates, 'LoomUpdates');
  h.data['/api/engine/node/update'] = { current: '0.1.2', latest: '0.1.3', available: true, can_apply: true };
  await button(h.render({ node: true }), 'Vérifier').props.onClick();
  await button(h.render(), 'Installer la mise à jour').props.onClick();
  assert.equal(h.posts[0][0], '/api/engine/node/update/apply');
  assert.match(h.confirmations[0][1], /arrêtera ses moteurs/);
});

test('node API view uses its protected endpoint without an ineffective network toggle', async () => {
  const h = harness(api, 'ApiSettings', { KIND_LABEL: {}, onChanged: () => () => {}, AbortController, engineState: () => ({ tone: 'muted' }), EngineKeys: 'EngineKeys', Copyable: 'Copyable', HarnessWiring: 'HarnessWiring' });
  h.data['/api/engine/openai'] = { worker: true, key_required: true, url_local: 'http://fixture:2511/v1', models: [] };
  const tree = await h.ready({ server: { node_managed: true, key_required: true, url: 'http://fixture:2511/v1' } });
  assert.equal(nodes(tree, 'Switch').length, 0);
  assert.match(textOf(tree), /2511\/v1/);
});

test('installed engines are grouped by machine and switch in their own registry', async () => {
  const used = [];
  const strata = { type: 'link', kind: 'strata', name: 'Strata', id: 'strata-one', scope: 'node', host: 'GPU tower', active: true, model: 'qwen4-35b-heretic-strata', url: 'http://127.0.0.1:8080' };
  const basalt = { type: 'link', kind: 'basalt', name: 'Basalt', id: 'basalt-one', scope: 'node', host: 'GPU tower', model: 'qwen4-basalt', url: 'http://127.0.0.1:18080' };
  const ollama = { type: 'link', kind: 'ollama', name: 'Ollama', id: 'ollama-one', scope: 'main', host: 'Serveur Loom', url: 'http://127.0.0.1:11434' };
  const build = { type: 'llama', id: 'bin:/b12977/llama-server', name: 'llama.cpp-b12977', path: '/b12977/llama-server', short: '~/b12977', isDefault: true, presets: [] };
  const h = harness(enginePage, 'InstalledEngines', {
    KIND_LABEL: {}, OverflowMenu: 'OverflowMenu', AddEngine: 'AddEngine', CatalogManager: 'CatalogManager', Engine: 'Engine',
    kindLabel: kind => kind, linkedEngineActive: status => !!status?.engine_direct,
    useLink: async link => { used.push(['link', link.id]); return true; }, useBuild: async b => { used.push(['build', b.path]); return true; },
    renameLink: async () => false, removeLink: async () => false,
  });
  h.env.app = { get: () => ({ serverInfo: { hostname: 'GPU tower' } }) };
  const inventory = { builds: [build], links: [strata, basalt, ollama], catalog: { engines: [] }, status: { engine_direct: true, active: true },
    node: { hostname: 'GPU tower', url: 'http://tower:2511' }, loaded: true, reload: async () => {} };
  const tree = await h.ready({ inventory, onAdd: () => {} });
  const hosts = flatten(tree).filter(n => n.props?.class === 'models-card engine-host');
  assert.deepEqual(hosts.map(n => textOf(nodes(n, 'h3'))), ['GPU tower', 'Serveur Loom']);
  const tower = textOf(hosts[0]);
  assert.match(tower, /llama\.cpp-b12977.*Strata.*En service.*Basalt/s);
  const rows = flatten(tree).filter(n => n.props?.class === 'models-row engine-instance');
  for (const row of rows) await button(row, 'Utiliser')?.props.onClick();
  assert.deepEqual(used, [['build', '/b12977/llama-server'], ['link', 'basalt-one'], ['link', 'ollama-one']]);
});

test('engine inventory names every llama.cpp build and resolves registries', async () => {
  const gets = [];
  const h = harness(inventory, 'llamaBuilds', { engineLabel: k => k, refreshEngineNode: async () => {}, refreshWorkspace: async () => {} });
  const builds = h.env.view({ config_bin: '/home/x/IA/llama.cpp/build/bin/llama-server',
    probes: ['/home/x/IA/llama.cpp/build/bin/llama-server', '/opt/other/llama.cpp/build/bin/llama-server'] },
    [{ name: 'Qwen', bin: '/home/x/IA/llama.cpp-b12977/llama-b12977/llama-server' }]);
  assert.deepEqual([...builds.map(b => b.name)], ['llama.cpp · IA', 'llama.cpp · other', 'llama.cpp-b12977']);
  assert.equal(builds[0].isDefault, true);
  assert.equal(builds[0].short, '~/IA/llama.cpp/build/bin/llama-server');
  assert.deepEqual([...builds[2].presets], ['Qwen']);
  const named = h.env.view({ config_bin: '/a/llama.cpp-b12977/llama-server', probes: ['/a/llama.cpp/build/bin/llama-server', '/a/prismml-llama.cpp/guided/llama-server'],
    versions: { '/a/llama.cpp-b12977/llama-server': 'b12977', '/a/llama.cpp/build/bin/llama-server': 'b12845', '/a/prismml-llama.cpp/guided/llama-server': 'b12128' } },
    [{ name: 'Qwen' }, { name: 'Bonsai', bin: '/a/prismml-llama.cpp/guided/llama-server' }]);
  assert.deepEqual(JSON.parse(JSON.stringify(named.map(b => [b.name, b.origin, b.presets]))), [
    ['llama.cpp b12977', 'prebuilt', ['Qwen']], ['llama.cpp b12845', 'compiled', []], ['prismml-llama.cpp b12128', 'prebuilt', ['Bonsai']]]);
  const links = harness(inventory, 'loadLinks', { engineLabel: k => k, get: async url => {
    gets.push(url);
    return url.endsWith('scope=main') ? { ok: true, connections: [{ id: 'main-one', name: 'Ollama' }] } : { ok: true, connections: [{ id: 'node-one', name: 'Strata' }] };
  } });
  links.env.app = { get: () => ({ serverInfo: { hostname: 'dev-vm' } }) };
  const result = await links.env.view({ hostname: 'GPU tower', url: 'http://tower:2511' });
  assert.deepEqual([...gets], ['/api/engines/connections', '/api/engines/connections?scope=main']);
  assert.deepEqual(JSON.parse(JSON.stringify(result.links.map(p => [p.id, p.scope, p.host]))), [['node-one', 'node', 'GPU tower'], ['main-one', 'main', 'dev-vm']]);
});

test('each saved machine node updates through its own endpoint, independent of the active engine', async () => {
  for (const id of ['gpu-a', 'gpu-b']) {
    const endpoint = '/api/machines/' + id + '/node/update';
    const h = harness(updates, 'LoomUpdates');
    h.data[endpoint] = { current: '0.1.4', latest: '0.2.1', available: true, can_apply: true };
    h.env.post = async (...args) => { h.posts.push(args); return { ok: true, version: '0.2.1', restarting: false }; };
    await button(h.render({ node: true, endpoint }), 'Vérifier').props.onClick();
    await button(h.render({ node: true, endpoint }), 'Installer la mise à jour').props.onClick();
    assert.equal(h.posts[0][0], endpoint + '/apply');
    assert.match(h.confirmations[0][1], /moteurs/);
    assert.equal(h.posts.length, 1);
  }
});

test('mobile Settings opens quick controls and links to each settings detail', () => {
  let phone = true;
  const h = harness(settings, 'SettingsPage', { usePhone: () => phone });
  let tree = h.render({ route: { sub: '' } });
  const home = flatten(tree).find(n => n.type?.name === 'PhoneSettings');
  assert.ok(home);
  assert.ok(!flatten(tree).some(n => n.type?.name === 'General'));
  const index = harness(settings, 'PhoneSettings', { AbortController, readNotificationSettings: async () => ({ ok: false }) });
  const page = index.render(home.props);
  assert.equal(nodes(page, 'nav').length, 1);
  assert.equal(nodes(page, 'Seg').length, 1);
  assert.equal(nodes(page, 'ListPick').length, 1);
  assert.ok(flatten(page).some(n => n.type?.name === 'DefaultChoice' && n.props.phone));
  assert.ok(flatten(page).some(n => n.type?.name === 'PushNotifications' && n.props.phone));
  const links = nodes(page, 'a');
  assert.equal(links.length, 8);
  for (const moved of ['Agents', 'API']) assert.ok(!links.some(n => textOf(n).trim() === moved), moved + ' lives on its own page');
  assert.equal(links.find(n => textOf(n).includes('Démarrage')).props.href, '#/settings/startup');
  for (const moved of ['Machines', 'Espaces de travail', 'Moteurs']) assert.ok(!links.some(n => textOf(n).includes(moved)), moved + ' lives on its domain page, not in Settings');
  assert.equal(links.find(n => textOf(n).includes('Internet')).props.href, '#/settings/internet');
  tree = h.render({ route: { sub: 'internet' } });
  assert.equal(nodes(tree, 'nav').length, 0);
  assert.ok(flatten(tree).some(n => n.type?.name === 'Internet'));
  assert.equal(nodes(tree, 'h1').map(textOf).join(''), 'Internet');
  tree = h.render({ route: { sub: 'unknown' } });
  assert.ok(flatten(tree).some(n => n.type?.name === 'PhoneSettings'));
  phone = false;
  tree = h.render({ route: { sub: 'internet' } });
  assert.equal(nodes(tree, 'nav').length, 1);
  assert.equal(nodes(tree, 'h1').map(textOf).join(''), 'Réglages');
});




const nodeMachines = fs.readFileSync(new URL('../next/js/features/settings/machines.js', import.meta.url), 'utf8');
const machinesPage = fs.readFileSync(new URL('../next/js/features/machines/page.js', import.meta.url), 'utf8');
const nodeMachineEnv = { setInterval: () => 1, clearInterval: () => {}, refreshEngineNode: async () => {}, refreshWorkspace: async () => {}, copyText: async () => true, MachineDialog: 'MachineDialog', ModelDirs: 'ModelDirs', DirectEngineForm: 'DirectEngineForm', LoomUpdates: 'LoomUpdates' };

test('Machines puts the interface first and keeps pairing separate from SSH setup', async () => {
  const h = harness(machinesPage, 'MachinesPage', {
    ...nodeMachineEnv, AbortController, MachineCard: 'MachineCard', MachineDetail: 'MachineDetail',
    PairDialog: 'PairDialog', Discovered: 'Discovered',
    visibleRefresh(task) { task(() => true); },
  });
  h.data['/api/machines'] = { ok: true, machines: [{ id: 'legacy', name: 'Old GPU', host: '192.168.1.20', user: 'gpu' }], offers: {} };
  h.data['/api/machines/local'] = { hostname: 'This machine', os: 'Linux' };
  h.data['/api/machines/metrics'] = { metrics: {} };
  h.data['/api/machines/roles'] = { roles: { engine: 'legacy', voice: 'local', codeman: '', files: 'local' } };
  h.data['/api/terminals'] = { terminals: [] };
  const tree = await h.ready({ route: {} });
  assert.deepEqual(nodes(tree, 'MachineCard').map(n => n.props.machine.id), ['local', 'legacy']);
  const adds = nodes(tree, 'button').filter(n => textOf(n) === 'Ajouter une machine');
  assert.equal(adds.length, 1);
  adds[0].props.onClick();
  const opened = h.render();
  assert.equal(nodes(opened, 'PairDialog').length, 1);
  assert.equal(nodes(opened, 'MachineDialog').length, 0);
  nodes(opened, 'PairDialog')[0].props.onClose();
  const detail = h.render({ route: { sub: 'legacy' } });
  assert.equal(nodes(detail, 'MachineDetail')[0].props.machine.id, 'legacy');
  assert.equal(nodes(detail, 'MachineDetail')[0].props.roles.engine, 'legacy');
});

test('Node stepper copies the installer, accepts a discovered URL, pairs and displays modules', async () => {
  let copied, closed;
  const h = harness(nodeMachines, 'PairDialog', { ...nodeMachineEnv, copyText: async text => { copied = text; return true; } });
  let tree = h.render({ start: {}, onClose: result => { closed = result; } });
  assert.match(textOf(tree), /Linux/);
  await button(tree, 'Copier').props.onClick();
  assert.equal(copied, 'curl -fsSL https://raw.githubusercontent.com/lucas-lepajollec/loom/main/install.sh | sh -s -- --node --listen lan');
  button(tree, 'Continuer').props.onClick();
  tree = h.render();
  const discovery = flatten(tree).find(n => n.type?.name === 'Discovered');
  discovery.props.onPair({ address: 'http://192.168.1.20:2511', port: 2511 });
  tree = h.render();
  assert.equal(nodes(tree, 'input')[0].props.value, 'http://192.168.1.20:2511');
  nodes(tree, 'input')[1].props.onInput({ target: { value: 'k7qm4xpa' } });
  h.env.post = async (...args) => { h.posts.push(args); return { ok: true, machine: { id: 'paired', name: 'GPU', modules: ['engine', 'terminal', 'observe'] } }; };
  await button(h.render(), 'Appairer').props.onClick();
  tree = h.render();
  assert.equal(h.posts[0][1].code, 'K7QM4XPA');
  assert.match(textOf(tree), /Machine appairée/);
  assert.equal(closed, undefined);
  const modules = flatten(tree).find(n => n.type?.name === 'NodeModules');
  assert.deepEqual(Array.from(modules.props.modules), ['engine', 'terminal', 'observe']);
  button(tree, 'Ouvrir la machine').props.onClick();
  assert.equal(closed.id, 'paired');
});

test('discovery uses the advertised full address once and node modules are read-only', async () => {
  let selected;
  const h = harness(nodeMachines, 'Discovered', nodeMachineEnv);
  h.data['/api/machines/discover'] = { nodes: [{ id: 'node', name: 'GPU', address: 'http://192.168.1.20:2511', port: 2511, version: '0.1.4' }] };
  const props = { onPair: n => { selected = n; } };
  await button(await h.ready(props), 'Chercher sur le réseau').props.onClick();
  const tree = await h.ready(props);
  button(tree, 'Appairer').props.onClick();
  assert.equal(selected.address, 'http://192.168.1.20:2511');
  assert.ok(!textOf(tree).includes('2511:2511'));
  const mods = harness(nodeMachines, 'NodeModules').render({ modules: ['engine', 'terminal'] });
  assert.match(textOf(mods), /Non annoncé/);
  assert.equal(nodes(mods, 'Switch').length, 0);
});

test('node connection and pairing prefer the saved URL over the default port', () => {
  const { env } = harness(nodeMachines, 'nodeAddress');
  const machine = { host: '192.168.1.20', port: 2222, node_url: 'http://192.168.1.20:2550' };
  assert.equal(env.view(machine), machine.node_url);
  assert.equal(env.view(machine, { url: 'https://node.example.test:8443' }), 'https://node.example.test:8443');
  assert.equal(env.view({ host: '2001:db8::20', port: 2222 }), '[2001:db8::20]:2511');
  assert.equal(env.view({}), '');
});

test('SSH migration shows progress and exact failures; manual pairing targets the same id', async () => {
  let complete, tick, changed = 0;
  const h = harness(nodeMachines, 'MachineMigration', { ...nodeMachineEnv, setInterval: fn => { tick = fn; return 1; }, post: (...args) => { h.posts.push(args); return new Promise(resolve => { complete = resolve; }); } });
  const m = { id: 'ssh-gpu', name: 'GPU', host: '192.168.1.20', user: 'gpu' };
  let tree = h.render({ m, onChange: () => changed++ });
  assert.match(textOf(tree), /Connectée en SSH \(ancienne méthode\)/);
  const pending = button(tree, 'Installer Loom Node via SSH').props.onClick();
  assert.match(textOf(h.render()), /Installation et démarrage/);
  h.data['/api/machines/ssh-gpu/node/migrate'] = { ok: true, phase: 'pairing' };
  tick(); await settle();
  assert.match(textOf(h.render()), /Appairage et conservation/);
  complete({ ok: false, error: 'ssh: connection refused exactly' }); await pending;
  tree = h.render();
  assert.match(textOf(tree), /ssh: connection refused exactly/);
  assert.equal(changed, 0);
  button(tree, 'Appairer manuellement').props.onClick({ preventDefault() {}, stopPropagation() {} });
  const dialog = flatten(h.render()).find(n => n.type?.name === 'PairDialog');
  assert.equal(dialog.props.start.address, '192.168.1.20:2511');
  assert.equal(dialog.props.start.machine_id, m.id);
});

test('node update header checks on mount and applies the displayed node version', async () => {
  const endpoint = '/api/machines/gpu/node/update';
  const h = harness(updates, 'LoomUpdates');
  h.data[endpoint] = { current: '0.1.4', latest: '0.2.0', available: true, can_apply: true };
  const tree = await h.ready({ node: true, compact: true, endpoint });
  const install = button(tree, 'Mettre à jour (0.2.0)');
  assert.ok(install);
  await install.props.onClick();
  assert.equal(h.posts[0][0], endpoint + '/apply');
  assert.equal(h.posts[0][1].version, '0.2.0');
});

test('engine shows observed acceleration and rebuilds an unhealthy source engine', async () => {
  const h = harness(settings, 'Engine');
  h.data['/api/llamacpp'] = { config_bin: '/fixture/build/bin/llama-server', commit: 'same', plan: { backend: 'cuda' }, can_update: true, update_kind: 'git', health: { healthy: false, observed: true, devices: [], error: 'No CUDA device' } };
  const tree = await h.ready();
  const acceleration = flatten(tree).find(n => n.props?.label === 'Accélération');
  assert.equal(textOf(acceleration), 'aucun');
  assert.ok(textOf(tree).includes('No CUDA device'));
  await button(tree, 'Recompiler').props.onClick();
  assert.equal(h.posts[0][0], '/api/llamacpp/update');
  assert.equal(h.posts[0][1].clean, true);
  h.data['/api/llamacpp'].health = { healthy: true, observed: true, devices: [{ id: 'Vulkan0', name: 'Real GPU' }] };
  const healthy = await h.ready();
  assert.ok(textOf(healthy).includes('Vulkan0'));
  assert.ok(!button(healthy, 'Recompiler'));
});

test('engine reports unknown probes and uses release updates for official binaries', async () => {
  const h = harness(settings, 'Engine');
  h.data['/api/llamacpp'] = { config_bin: '/fixture/llama-server', can_update: true, update_kind: 'prebuilt', plan: { backend: 'cuda' }, health: { healthy: false, observed: false, devices: [], error: 'Device probe failed' } };
  const tree = await h.ready();
  const acceleration = flatten(tree).find(n => n.props?.label === 'Accélération');
  assert.equal(textOf(acceleration), 'Inconnu');
  await button(tree, 'Mettre à jour').props.onClick();
  assert.equal(h.posts[0][0], '/api/llamacpp/prebuilt');
  assert.ok(!button(tree, 'Recompiler'));
});

const agentAccess = fs.readFileSync(new URL('../next/js/features/settings/kit.js', import.meta.url), 'utf8')
  + fs.readFileSync(new URL('../next/js/features/settings/agent-access.js', import.meta.url), 'utf8');
const agentEnv = { location: { origin: 'https://loom.example' }, setInterval: () => 0, clearInterval: () => {}, Intl };
const { agentSetups, clientName } = harness(agentAccess, '({ agentSetups, clientName })', agentEnv).env.view;
const agentHarness = gateway => {
  const h = harness(agentAccess, 'AgentAccess', agentEnv);
  h.data['/api/mcp/gateway'] = gateway;
  h.data['/api/policy'] = { version: 1, migrated: true, rules: [{ id: 'kept', scope: 'global', subject: 'agent.fetch', decision: 'deny', conditions: {} }] };
  return h;
};

test('agent access shows the token once with Claude Code (user scope), Codex and generic setups', async () => {
  const h = agentHarness({ token_set: false, agents: 'available', last_used: 0, last_client: '' });
  h.env.post = async (...args) => { h.posts.push(args); return { ok: true, token: 'SYNTHETIC-TOKEN' }; };
  await button(await h.ready(), 'Créer un jeton').props.onClick();
  const dialog = flatten(h.render()).find(n => n.type?.name === 'SetupDialog');
  assert.equal(h.posts[0][0], '/api/mcp/gateway/token');
  assert.equal(dialog.props.token, 'SYNTHETIC-TOKEN');
  const setups = agentSetups(dialog.props.url, dialog.props.token);
  assert.equal(setups.claude, 'claude mcp add --scope user --transport http loom https://loom.example/mcp/loom --header "Authorization: Bearer SYNTHETIC-TOKEN"');
  assert.match(setups.codex, /^\[mcp_servers\.loom\]\nurl = "https:\/\/loom\.example\/mcp\/loom"\nhttp_headers = \{ "Authorization" = "Bearer SYNTHETIC-TOKEN" \}$/);
  assert.equal(JSON.parse(setups.json).mcpServers.loom.headers.Authorization, 'Bearer SYNTHETIC-TOKEN');
  dialog.props.onClose();
  assert.ok(!flatten(h.render()).some(n => n.type?.name === 'SetupDialog'), 'the token is forgotten once closed');
});

test('agent access reports the last agent and toggles the two confirm rules without touching others', async () => {
  const h = agentHarness({ token_set: true, agents: 'available', last_used: Math.floor(Date.now() / 1000) - 120, last_client: 'claude-code' });
  const tree = await h.ready();
  assert.match(textOf(tree), /Claude Code, il y a 2 minutes/);
  const ask = () => flatten(h.render()).find(n => n.type === 'Switch' && /demander/.test(n.props.label));
  const plain = v => JSON.parse(JSON.stringify(v)); // tableaux du contexte vm
  assert.equal(ask().props.checked, false);
  h.env.post = async (url, body) => { h.posts.push([url, body]); return body; };
  await ask().props.onChange(true);
  const on = h.posts.at(-1)[1].rules;
  assert.deepEqual(plain(on.map(r => r.id)), ['kept', 'agent-access-ask-run', 'agent-access-ask-session', 'agent-access-ask-subagent']);
  assert.deepEqual(plain(on.slice(1).map(r => [r.subject, r.decision])), [['mcp.tool:loom/loom_machine_run', 'confirm'], ['mcp.tool:agents/start_session', 'confirm'], ['mcp.tool:loom/loom_subagent_spawn', 'confirm']]);
  assert.equal(ask().props.checked, true);
  await ask().props.onChange(false);
  assert.deepEqual(plain(h.posts.at(-1)[1].rules.map(r => r.id)), ['kept']);
  assert.equal(clientName('codex-mcp-client'), 'Codex');
});

test('agent access can revoke an active token after confirmation', async () => {
  const h = agentHarness({ token_set: true, agents: 'available', last_used: 0, last_client: '' });
  h.env.confirm = async () => true;
  h.env.post = async (...args) => { h.posts.push(args); return { ok: true, token_set: false }; };
  const tree = await h.ready();
  await button(tree, 'Révoquer').props.onClick();
  assert.equal(h.posts[0][0], '/api/mcp/gateway/token');
  assert.deepEqual(JSON.parse(JSON.stringify(h.posts[0][1])), { revoke: true });
});

test('engine catalog and connection probes validate their distinct API shapes', () => {
  const catalog = {
    host: { os: 'linux', arch: 'amd64', accelerators: ['CPU', 'CUDA'], gpu_count: 1 },
    engines: [{ id: 'sglang', name: 'SGLang', formats: ['Safetensors'], capabilities: [], install_options: ['python'], link_options: ['url'] }],
    connections: [{ id: 'saved', url: 'http://127.0.0.1:30000', kind: 'sglang', active: true, key_set: true }],
    active_engine: { kind: 'sglang' },
  };
  assert.equal(validData(catalog, '/api/engines/catalog'), true);
  assert.equal(validData({ ...catalog, engines: [{ ...catalog.engines[0], formats: null }] }, '/api/engines/catalog'), false);
  assert.equal(validData({ ...catalog, connections: [{}] }, '/api/engines/catalog'), false);
  assert.equal(validData({ ok: true, kind: 'ollama', models: [] }, '/api/engines/connections'), true);
  assert.equal(validData({ ok: true, kind: 'ollama', models: {} }, '/api/engines/connections'), false);
  assert.equal(validData([{ name: 'qwen', loaded: null, quantization: 'Q4_K_M' }], '/api/models'), true);
  assert.equal(validData([{ name: 'qwen', loaded: 'true' }], '/api/models'), false);
});
