// Captures pages of a running Loom for visual review.
// Usage: node shot.mjs <base> <outdir> <route> [route…]  (BASE like http://127.0.0.1:2597/)
import { chromium, devices } from 'playwright';
const [base, out, ...routes] = process.argv.slice(2);
const browser = await chromium.launch();
for (const [label, ctxOpts] of [['desk', { viewport: { width: 1440, height: 900 } }], ['phone', { ...devices['iPhone 13'] }]]) {
  const ctx = await browser.newContext({ ...ctxOpts, colorScheme: 'dark' });
  const page = await ctx.newPage();
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
  for (const r of routes) {
    await page.goto(base + '#/' + r);
    await page.waitForTimeout(3500);
    const name = `${out}/${label}-${r.replace(/[^a-z0-9]+/gi, '_')}.png`;
    await page.screenshot({ path: name });
    console.log(name, errors.splice(0).join(' | ').slice(0, 400));
  }
  await ctx.close();
}
await browser.close();
