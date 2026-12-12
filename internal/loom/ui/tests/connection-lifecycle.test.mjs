import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
const source = fs.readFileSync(new URL('../next/js/core/poll.js', import.meta.url), 'utf8');
const module = {};
vm.runInNewContext(source.replace(/^export /gm, '') + '\nglobalThis.connection = typeof visibleConnection === "function" ? visibleConnection : undefined;', module);
const settle = () => new Promise(r => setImmediate(r));
function surface() {
  const listeners = new Map(), timers = new Map(); let seq = 0;
  return { listeners, timers, document: { hidden: false, addEventListener: (n, f) => listeners.set(n, f), removeEventListener: n => listeners.delete(n) },
    navigator: { onLine: true }, AbortController, addEventListener: (n, f) => listeners.set(n, f), removeEventListener: n => listeners.delete(n),
    setTimeout: f => { timers.set(++seq, f); return seq; }, clearTimeout: n => timers.delete(n) };
}
test('one observation connection survives suspend, bfcache, offline and reconnect; old callbacks cannot publish', async () => {
  assert.equal(typeof module.connection, 'function');
  const env = surface(), owners = []; let closed = 0;
  const stop = module.connection(owner => { owners.push(owner); return () => closed++; }, 4000, env);
  await settle(); assert.equal(owners.length, 1); assert.equal(owners[0].alive(), true);
  env.document.hidden = true; env.listeners.get('visibilitychange')();
  assert.equal(closed, 1); assert.equal(owners[0].signal.aborted, true); assert.equal(owners[0].alive(), false);
  env.document.hidden = false; env.listeners.get('pageshow')({ persisted: true }); await settle(); assert.equal(owners.length, 2);
  owners[0].retry(); assert.equal(env.timers.size, 0);
  owners[1].retry(); assert.equal(closed, 2); assert.equal(env.timers.size, 1);
  [...env.timers.values()][0](); await settle(); assert.equal(owners.length, 3);
  env.navigator.onLine = false; env.listeners.get('offline')(); assert.equal(closed, 3);
  env.navigator.onLine = true; env.listeners.get('online')(); await settle(); assert.equal(owners.length, 4);
  stop(); assert.equal(closed, 4); assert.equal(env.listeners.size, 0); assert.equal(env.timers.size, 0);
});
test('late async connection cleanup runs after suspension and cannot replace the resumed connection', async () => {
  assert.equal(typeof module.connection, 'function');
  const env = surface(), finish = []; let closed = 0;
  const stop = module.connection(() => new Promise(r => finish.push(r)), 1000, env);
  env.listeners.get('pagehide')(); env.listeners.get('pageshow')({ persisted: true });
  assert.equal(finish.length, 2);
  finish[0](() => closed++); await settle(); assert.equal(closed, 1);
  finish[1](() => closed++); await settle(); stop(); assert.equal(closed, 2);
});

test('the real terminal view reattaches after mobile resume without opening a process or replaying input', async () => {
  const terminalSource = fs.readFileSync(process.env.LOOM_TERMINAL_BASELINE || new URL('../next/js/features/terminals/page.js', import.meta.url), 'utf8');
  const sockets = [], posts = [], effects = [], env = surface(); let writes = 0, resets = 0;
  class Socket {
    constructor() { this.readyState = 1; sockets.push(this); }
    send() {} close() { this.readyState = 3; }
  }
  class Terminal {
    cols = 80; rows = 24;
    loadAddon() {} open() {} reset() { resets++; } focus() {} dispose() {} onData() {} write() { writes++; }
  }
  const context = { ...env, t: key => key, html: () => null, cls: () => '',
    document: { ...env.document, documentElement: {} }, location: { protocol: 'http:', host: 'fixture' },
    getComputedStyle: () => ({ getPropertyValue: () => '' }), WebSocket: Socket, ResizeObserver: class { observe() {} disconnect() {} },
    window: { Terminal, FitAddon: { FitAddon: class { fit() {} } } },
    useRef: () => ({ current: {} }), useState: v => [v, () => {}], useEffect: fn => effects.push(fn),
    visibleConnection: (connect, delay) => module.connection(connect, delay, env),
    post: async (...args) => { posts.push(args); return { ok: true, ticket: 'synthetic' }; },
    loadXterm: () => Promise.resolve(context.window), disposeTerm: term => term?.dispose(),
  };
  vm.runInNewContext(terminalSource.replace(/^import .*;\n/gm, '').replace(/^export /gm, '') + '\nglobalThis.view = TermView;', context);
  context.view({ t: { id: 'existing', title: 'Shell', running: true } });
  const stop = effects[0](); await settle(); assert.equal(sockets.length, 1);
  const oldMessage = sockets[0].onmessage;
  env.listeners.get('pagehide')?.(); env.listeners.get('pageshow')?.({ persisted: true });
  await settle(); assert.equal(sockets.length, 2);
  oldMessage({ data: new ArrayBuffer(4) }); assert.equal(writes, 0);
  sockets[1].onopen(); assert.equal(resets, 1, 'server scrollback replay replaces prior terminal output');
  assert.deepEqual(posts.map(p => p[0]), ['/api/terminals/ticket', '/api/terminals/ticket']);
  assert.equal(posts[1][1].id, 'existing');
  stop(); assert.equal(sockets[1].readyState, 3);
});
