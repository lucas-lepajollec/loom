// Run with the Playwright dependencies installed and a fresh Loom binary.
// node tools/tests/ui-routes/agent-terminal.mjs bin/loom
import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { once } from 'node:events';
import { mkdtempSync, rmSync, mkdirSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';
import { chromium } from 'playwright';

const binary = resolve(process.argv[2] || 'bin/loom');
const probe = createServer().listen(0, '127.0.0.1');
await once(probe, 'listening');
const port = probe.address().port;
await new Promise(resolve => probe.close(resolve));
const base = 'http://127.0.0.1:' + port;
const dir = mkdtempSync(join(tmpdir(), 'loom-agent-terminal-'));
const data = join(dir, 'data');
const home = join(dir, 'home');
mkdirSync(home);
const env = { ...process.env, LOOM_HOME: data, LOOM_WEB_HOST: '127.0.0.1', LOOM_AGENTS_NO_SCOPE: '1',
  HOME: home, XDG_CONFIG_HOME: join(home, '.config'), XDG_DATA_HOME: join(home, '.local/share'), SHELL: '/bin/sh' };
const socket = 'loom-agents-' + createHash('sha256').update(data).digest('hex').slice(0, 8);
let server, browser, log = '';
const start = async () => {
  server = spawn(binary, ['web', String(port)], { env, stdio: ['ignore', 'pipe', 'pipe'] });
  for (const stream of [server.stdout, server.stderr]) stream.on('data', chunk => { log = (log + chunk).slice(-2000); });
  for (let i = 0; i < 100; i++) {
    try { if ((await fetch(base + '/api/ping')).ok) return; } catch (_) {}
    await sleep(100);
  }
  throw new Error('Loom failed to start\n' + log);
};
const stop = async () => {
  if (server?.exitCode !== null || server?.signalCode !== null) return;
  const exited = once(server, 'exit');
  server.kill('SIGTERM');
  await exited;
};
const api = async (path, body) => {
  const opts = body === undefined ? {} : {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  };
  const response = await fetch(base + path, opts);
  assert(response.ok, path + ' returned ' + response.status + '\n' + log);
  const result = await response.json();
  assert.notEqual(result.success, false, JSON.stringify(result));
  return result.data ?? result;
};

try {
  await start();
  await api('/api/prefs', { onboarded: '1', lang: 'en' });
  assert.equal((await api('/api/codeman/config')).backend, 'loom');
  const root = '/api/codeman/v1/sessions';
  const createShell = async name => {
    const { id } = await api(root, { mode: 'shell', name, workingDir: dir });
    await api(`${root}/${id}/shell`, {});
    return id;
  };
  const id = await createShell('Terminal fixture');
  const other = await createShell('Second terminal fixture');
  const path = `${root}/${id}`;
  const input = text => api(path + '/input', { input: text + '\r', useMux: true });
  await input('i=0; while [ "$i" -lt 120 ]; do printf "history-%03d\\n" "$i"; i=$((i+1)); done');
  assert.equal((await api(path + '/wait-output?match=history-119&from=buffer&timeout=5000')).wait.matched, true);

  browser = await chromium.launch({ args: ['--enable-unsafe-swiftshader'] });
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: 'block' });
  await context.addInitScript(() => {
    let Terminal;
    Object.defineProperty(globalThis, 'Terminal', {
      get: () => Terminal,
      set: Ctor => {
        Terminal = Ctor;
        const open = Ctor.prototype.open;
        Ctor.prototype.open = function (element) {
          window.fixtureTerminal = this;
          return open.call(this, element);
        };
      },
    });
  });
  const page = await context.newPage();
  const errors = [], sent = [], snapshots = [];
  page.on('pageerror', err => errors.push(err.stack || err.message));
  page.on('websocket', ws => {
    if (!ws.url().includes('/api/codeman/ws/')) return;
    ws.on('framesent', ({ payload }) => {
      const m = JSON.parse(payload);
      if (m.t === 'z') sent.push(m);
    });
    ws.on('framereceived', ({ payload }) => {
      const m = JSON.parse(payload);
      if (m.t === 's') snapshots.push(m);
    });
  });
  const waitText = text => page.waitForFunction(text => {
    const buf = window.fixtureTerminal?.buffer.active;
    if (!buf) return false;
    for (let i = 0; i < buf.length; i++) if (buf.getLine(i)?.translateToString(true).includes(text)) return true;
    return false;
  }, text);
  const grid = () => page.evaluate(() => [window.fixtureTerminal.cols, window.fixtureTerminal.rows]);
  const checkGeometry = async () => {
    const { captureCols, captureRows } = await api(path + '/terminal');
    assert.deepEqual(await grid(), [captureCols, captureRows]);
  };

  await page.goto(base + '/#/agents/s/' + id);
  await page.locator('.cm-term-open').waitFor();
  await waitText('history-000');
  await waitText('history-119');
  await page.waitForFunction(() => window.fixtureTerminal.buffer.active.baseY > 20);
  await page.waitForTimeout(500);
  await checkGeometry();

  const separator = await page.locator('.cm-insp-resize').boundingBox();
  assert(separator);
  const sizeBeforeDrag = await grid();
  const startCount = sent.length;
  await page.evaluate(() => {
    const term = window.fixtureTerminal;
    term.scrollToLine(term.buffer.active.baseY - 15);
  });
  await page.mouse.move(separator.x + separator.width / 2, separator.y + 30);
  await page.mouse.down();
  for (let i = 1; i <= 30; i++) {
    await page.mouse.move(separator.x - 3 * i, separator.y + 30);
  }
  await page.waitForTimeout(220);
  assert.equal(sent.length, startCount);
  await page.mouse.up();
  await page.waitForTimeout(700);
  assert.equal(sent.length, startCount + 1);
  assert.notDeepEqual(await grid(), sizeBeforeDrag);
  await checkGeometry();
  assert.equal(await page.evaluate(() => {
    const { baseY, viewportY } = window.fixtureTerminal.buffer.active;
    return baseY - viewportY;
  }), 15);

  const beforeOffline = snapshots.length;
  await context.setOffline(true);
  await page.waitForFunction(() => !navigator.onLine);
  await input('printf "while-%s\\n" offline');
  await context.setOffline(false);
  await page.locator('.cm-term-open').waitFor();
  await waitText('while-offline');
  assert(snapshots.length > beforeOffline);
  await input('printf "live-%s\\n" recovered');
  await waitText('live-recovered');

  const beforeRestart = snapshots.length;
  await stop();
  await page.locator('.cm-term-disconnected, .cm-term-connecting').waitFor();
  await start();
  await page.locator('.cm-term-open').waitFor();
  await waitText('history-000');
  await waitText('while-offline');
  assert(snapshots.length > beforeRestart);
  await checkGeometry();
  assert(sent.every(m => m.c >= 12 && m.r >= 4));

  const lostContext = await page.evaluate(() => {
    for (const canvas of document.querySelectorAll('.cm-term .xterm-screen canvas')) {
      const ext = canvas.getContext('webgl2')?.getExtension('WEBGL_lose_context');
      if (ext) {
        ext.loseContext();
        return true;
      }
    }
    return false;
  });
  await page.locator('.cm-term .xterm-rows').waitFor();
  await checkGeometry();
  if (lostContext) console.log('WebGL context loss fell back to the DOM renderer.');

  await page.evaluate(id => {
    window.previousTerminal = window.fixtureTerminal;
    location.hash = '#/agents/s/' + id;
  }, other);
  await page.waitForFunction(() => window.previousTerminal !== window.fixtureTerminal);
  await page.locator('.cm-term-open').waitFor();
  assert.equal(await page.locator('.xterm').count(), 1);
  assert.deepEqual(errors, []);
  console.log('Agent terminal passed 30 drag steps, geometry and scrollback checks, offline recovery, restart, and session switching.');
} finally {
  await browser?.close();
  await stop();
  spawnSync('tmux', ['-L', socket, 'kill-server'], { env, stdio: 'ignore' });
  rmSync(dir, { recursive: true, force: true });
}
