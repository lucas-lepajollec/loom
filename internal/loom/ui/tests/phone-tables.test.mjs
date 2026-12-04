import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import htm from '../next/vendor/htm.mjs';

const flat = node => Array.isArray(node) ? node.flatMap(flat) : node && typeof node === 'object' ? [node, ...(node.children || []).flatMap(flat)] : [];
function render(file, name, states, overrides = {}) {
  const source = fs.readFileSync(process.env.LOOM_TABLES_BASELINE ? new URL(file, 'file://' + process.env.LOOM_TABLES_BASELINE + '/') : new URL('../next/js/features/' + file, import.meta.url), 'utf8');
  const env = {};
  for (const match of source.matchAll(/^import \{([^}]+)\}/gm)) for (const symbol of match[1].split(',')) { const local = symbol.trim().split(/\s+as\s+/).pop(); env[local] = local; }
  Object.assign(env, { html: htm.bind((tag, props, ...children) => ({ tag, props: props || {}, children: children.flat(Infinity) })), t: key => key,
    useState: initial => [states.length ? states.shift() : typeof initial === 'function' ? initial() : initial, () => {}], useEffect() {}, useRef: value => ({ current: value }), cls: (...args) => args.filter(Boolean).join(' '), ...overrides });
  vm.runInNewContext(source.replace(/^import .*;\n/gm, '').replace(/^export /gm, '') + '\nglobalThis.view = ' + name + ';', env);
  return flat(env.view({ machines: [], machine: { id: 'synthetic', name: 'Synthetic' } }));
}

test('local model metrics retain their labels when the desktop table header is hidden', () => {
  const nodes = render('local/page.js', 'Library', [], { useStore: (_s, select) => select({ models: [{ name: 'synthetic-Q4_K_M.gguf', path: '/synthetic/model.gguf', dir: '/synthetic', size: 1024 }], presets: [], status: null }),
    app: { get: () => ({}) }, baseName: s => s, fmtBytes: n => n + ' B', vendorOf: () => 'synthetic', inspectTrigger: () => ({}), linkedEngineActive: () => false });
  for (const label of ['local.page.quant', 'local.page.fichier', 'local.page.memoire_estimee']) assert.ok(nodes.some(n => n.props['data-label'] === label), label + ' needs a metric label');
});
