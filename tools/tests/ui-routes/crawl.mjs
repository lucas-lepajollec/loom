// Parcourt chaque page de l'interface Loom v2 sur un vrai binaire Loom, en format
// ordinateur et téléphone, avec une installation neuve puis une machine distante
// simulée et des réponses API dégradées + récupération.
// Usage : node tools/tests/ui-routes/crawl.mjs bin/loom
import { chromium, webkit, devices } from 'playwright';
import { spawn } from 'node:child_process';
import { mkdtempSync, rmSync, mkdirSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import net from 'node:net';
import { phoneLayoutIssues } from './layout.mjs';

const binary = resolve(process.argv[2] || 'bin/loom');
const requestedPort = Number(process.env.CRAWL_PORT || 0);
const port = await new Promise((ok, reject) => {
  const s = net.createServer().on('error', reject).listen(requestedPort, '127.0.0.1', () => {
    const p = s.address().port;
    s.close(() => ok(p));
  });
}).catch(e => { console.error('UI route crawl cannot start isolated server: ' + e.message); process.exit(1); });

const dir = mkdtempSync(join(tmpdir(), 'loom-ui-routes-'));
for (const d of ['home', 'data']) mkdirSync(join(dir, d));
const env = {
  ...process.env,
  HOME: join(dir, 'home'),
  XDG_CONFIG_HOME: join(dir, 'home/.config'),
  XDG_DATA_HOME: join(dir, 'home/.local/share'),
  LOOM_HOME: join(dir, 'data'),
  LOOM_WEB_HOST: '127.0.0.1',
};
for (const key of ['PI_CODING_AGENT_DIR', 'HERMES_HOME', 'DSH_HOME', 'CODEX_HOME', 'CLAUDE_CONFIG_DIR', 'OPENCODE_CONFIG', 'OPENCODE_CONFIG_DIR', 'LOOM_NODE_HOME']) {
  delete env[key];
}

const server = spawn(binary, ['web', String(port)], { env, stdio: ['ignore', 'ignore', 'pipe'] });
let serverLog = '';
server.stderr.on('data', d => { serverLog = (serverLog + d).slice(-4000); });
const base = `http://127.0.0.1:${port}/`;
const stop = () => { server.kill('SIGTERM'); rmSync(dir, { recursive: true, force: true }); };

const remote = {
  id: 'remote-box',
  name: 'remote-box',
  host: '192.0.2.10',
  os: 'linux',
  kind: 'node',
  version: '0.3.1',
  modules: ['terminal', 'observe', 'files'],
};

const mockRemote = async route => {
  const u = new URL(route.request().url());
  if (u.pathname === '/api/machines') return route.fulfill({ json: { ok: true, machines: [remote] } });
  if (u.pathname === '/api/machines/metrics') return route.fulfill({ json: { ok: true, metrics: { [remote.id]: { cpu: 12, ram_pct: 40 } } } });
  if (u.pathname === '/api/local-ai') return route.fulfill({ json: { ok: true, machines: [{ machine_id: 'local', machine_name: 'fixture', hostname: 'fixture', online: true, engines: [], models: [], gpus: [] }], config: { model_dirs: [], unsloth_url: {} } } });
  if (u.pathname === '/api/agents/inventory') return route.fulfill({ json: { ok: true, machines: [{ machine_id: 'local', machine_name: 'fixture', hostname: 'fixture', online: true, can_launch: true, agents: [] }] } });
  if (u.pathname === '/api/machines/ssh') return route.fulfill({ json: { ok: true, machines: [{ machine_id: 'local', machine_name: 'fixture', hostname: 'fixture', online: true, outbound: [], public_keys: [], authorized_keys: [] }] } });
  return route.continue();
};

const failures = [];
try {
  for (let i = 0; ; i++) {
    try { if ((await fetch(base + 'api/ping')).ok) break; } catch (_) {}
    if (i > 100) throw new Error('Loom did not start:\n' + serverLog);
    await new Promise(r => setTimeout(r, 200));
  }
  await fetch(base + 'api/prefs', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ onboarded: '1', lang: process.env.CRAWL_LANG || 'en' }),
  });

  let routes = [
    'machines', 'machines/local', 'machines/' + remote.id,
    'terminals', 'files', 'local', 'agents', 'quotas', 'cloud', 'connections',
    'settings', 'settings/general', 'settings/startup', 'settings/notifications',
    'settings/policy', 'settings/doctor', 'settings/security', 'settings/about',
  ];
  if (process.env.CRAWL_ROUTES) routes = routes.filter(r => new RegExp(process.env.CRAWL_ROUTES).test(r));

  const inspect = async (page, errors, label) => {
    const st = await page.evaluate(() => ({
      crash: (document.querySelector('.page-crash pre') || {}).textContent || '',
      guarded: !!document.querySelector('.page-crash'),
      bar: (document.querySelector('.client-error') || {}).textContent || '',
      views: document.querySelectorAll('.view').length,
    }));
    if (st.guarded) failures.push(`${label}: PageGuard: ${st.crash.split('\n')[0]}`);
    if (st.bar) failures.push(`${label}: ${st.bar}`);
    if (st.views !== 1) failures.push(`${label}: ${st.views} views mounted`);
    if (page.viewportSize().width <= 390) {
      for (const issue of await page.evaluate(phoneLayoutIssues)) failures.push(`${label}: layout: ${issue}`);
    }
    for (const e of errors.splice(0)) failures.push(`${label}: ${e}`);
  };

  let checks = 0;
  const runCase = async (browser, { name, form, context, scenario, r }) => {
    const label = `${name}/${form}/${scenario} #/${r}`;
    const ctx = await browser.newContext(context);
    const page = await ctx.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push('pageerror: ' + (e.message || e)));
    page.on('console', m => {
      if (m.type() === 'error' && !/Failed to load resource|status of (401|502|503)|net::ERR_|interactive-widget/.test(m.text())) {
        errors.push('console: ' + m.text());
      }
    });
    try {
      await page.addInitScript(() => {
        try { localStorage.setItem('loom-v2-welcome-seen', '1'); } catch (_) {}
      });
      if (scenario === 'healthy') {
        await page.route('**/api/**', mockRemote);
      } else if (scenario === '502') {
        let degraded = true;
        await page.route('**/api/**', route => {
          const u = new URL(route.request().url());
          if (degraded && u.pathname !== '/api/ping' && u.pathname !== '/api/auth/status' && u.pathname !== '/api/prefs') {
            return route.fulfill({ status: 502, contentType: 'text/plain', body: 'Bad Gateway' });
          }
          return mockRemote(route);
        });
        await page.goto(base + '#/' + r, { waitUntil: 'domcontentloaded' });
        await page.waitForTimeout(450);
        await inspect(page, errors, label + ' degraded');
        degraded = false;
        await page.evaluate(() => { location.hash = '#/machines'; });
        await page.waitForTimeout(150);
        await page.evaluate(target => { location.hash = '#/' + target; }, r);
        await page.waitForTimeout(450);
        await inspect(page, errors, label + ' recovery');
        checks++;
        return;
      }
      await page.goto(base + '#/' + r, { waitUntil: 'domcontentloaded' });
      await page.waitForTimeout(450);
      await inspect(page, errors, label);
      checks++;
    } catch (e) {
      failures.push(`${label}: ${e.stack || e}`);
    } finally {
      await ctx.close();
    }
  };

  const [shardIndex, shardCount] = (process.env.CRAWL_SHARD || '1/1').split('/').map(Number);
  const concurrency = Math.max(1, +process.env.CRAWL_CONCURRENCY || 4);
  const scenarios = process.env.CRAWL_SCENARIOS ? process.env.CRAWL_SCENARIOS.split(',') : ['fresh', 'healthy', '502'];

  for (const [name, engine, forms] of [
    ['chromium', chromium, [['desktop', { viewport: { width: 1360, height: 860 } }], ['phone', { ...devices['iPhone 15'], viewport: { width: 390, height: 844 } }], ['phone-small', { ...devices['iPhone 15'], viewport: { width: 320, height: 740 } }]]],
    ['webkit', webkit, [['phone', { ...devices['iPhone 15'], viewport: { width: 390, height: 844 } }], ['phone-small', { ...devices['iPhone 15'], viewport: { width: 320, height: 740 } }]]],
  ]) {
    if (process.env.CRAWL_ENGINE && process.env.CRAWL_ENGINE !== name) continue;
    const cases = [];
    for (const [form, context] of forms) {
      const planned = form === 'phone-small' ? ['fresh', 'healthy'] : scenarios;
      for (const scenario of planned) {
        for (const r of routes) {
          if (scenario === 'fresh' && r === 'machines/' + remote.id) continue;
          cases.push({ name, form, context, scenario, r });
        }
      }
    }
    const mine = cases.filter((_, i) => i % shardCount === shardIndex - 1);
    if (!mine.length) continue;
    let browser;
    try { browser = await engine.launch(); }
    catch (e) {
      if (name !== 'webkit' || process.env.CI || !/Executable doesn't exist|Host system is missing dependencies|error while loading shared libraries|cannot open shared object file/.test(String(e))) throw e;
      console.log(`SKIP WebKit iPhone crawl: ${String(e).split('\n').slice(0, 2).join(' ')}`);
      continue;
    }
    const started = Date.now();
    try {
      let next = 0;
      await Promise.all(Array.from({ length: concurrency }, async () => {
        while (next < mine.length) await runCase(browser, mine[next++]);
      }));
    } finally {
      await browser.close();
    }
    console.log(`UI crawl ${name}: ${mine.length} cases (shard ${shardIndex}/${shardCount}) in ${Math.round((Date.now() - started) / 1000)} s`);
  }
  console.log(`UI route crawl: ${routes.length} routes, ${checks} isolated checks`);
} catch (e) {
  failures.push(String(e && e.stack || e));
} finally {
  stop();
}
if (failures.length) {
  console.error([...new Set(failures)].join('\n'));
  process.exit(1);
}
console.log('UI route crawl passed');
