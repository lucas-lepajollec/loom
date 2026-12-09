import test from 'node:test';
import assert from 'node:assert/strict';
import { arrange, mergeMentions, previewKey, touchPref, closePref, closeAllPref, clearHistoryPref, OPEN_LIMIT } from '../next/js/features/previews/deck.js';
import { collectTurnMentions } from '../next/js/features/agents/panel-helpers.js';

const file = path => ({ kind: 'file', path });
const mentionsOf = (...list) => mergeMentions({}, list.map(([path, at]) => ({ item: file(path), at })));
const prefs = () => ({ closed: {}, touched: {}, cleared: 0 });

test('the bar keeps the ten most recent previews and moves older ones to history', () => {
  const list = Array.from({ length: 14 }, (_, i) => [`docs/f${i}.md`, 100 + i]);
  const { open, history } = arrange(mentionsOf(...list), prefs());
  assert.equal(open.length, OPEN_LIMIT);
  assert.equal(open[0].item.path, 'docs/f13.md');
  assert.deepEqual(history.map(e => e.item.path), ['docs/f3.md', 'docs/f2.md', 'docs/f1.md', 'docs/f0.md']);
  assert.ok(history.every(e => e.reason === 'older'));
});

test('a new mention brings an older or closed preview back to the front', () => {
  let mentions = mentionsOf(['a.md', 1], ['b.md', 2]);
  let p = closePref(prefs(), previewKey(file('a.md')), 5);
  let r = arrange(mentions, p);
  assert.deepEqual(r.open.map(e => e.item.path), ['b.md']);
  assert.equal(r.history[0].reason, 'closed');
  mentions = mergeMentions(mentions, [{ item: file('a.md'), at: 9 }]);
  r = arrange(mentions, p);
  assert.deepEqual(r.open.map(e => e.item.path), ['a.md', 'b.md']);
  assert.equal(mergeMentions(mentions, [{ item: file('a.md'), at: 3 }]), mentions, 'an older mention changes nothing');
});

test('an explicit open counts as the most recent mention and the shown preview is never evicted', () => {
  const list = Array.from({ length: 12 }, (_, i) => [`f${i}.md`, 100 + i]);
  const mentions = mentionsOf(...list);
  const p = touchPref(prefs(), file('f0.md'), 500);
  assert.equal(arrange(mentions, p).open[0].item.path, 'f0.md');
  const shown = previewKey(file('f1.md'));
  const r = arrange(mentions, prefs(), shown);
  assert.equal(r.open.length, OPEN_LIMIT);
  assert.ok(r.open.some(e => e.key === shown));
});

test('close all and clear history', () => {
  const mentions = mentionsOf(['a.md', 1], ['b.md', 2]);
  let p = closeAllPref(prefs(), Object.keys(mentions), 10);
  let r = arrange(mentions, p);
  assert.equal(r.open.length, 0);
  assert.equal(r.history.length, 2);
  p = clearHistoryPref(p, 20);
  r = arrange(mentions, p);
  assert.equal(r.history.length, 0);
  r = arrange(mergeMentions(mentions, [{ item: file('c.md'), at: 30 }]), p);
  assert.deepEqual(r.open.map(e => e.item.path), ['c.md']);
});

test('collectTurnMentions reads every turn, visual edits and local apps, stamped by turn time', () => {
  const turns = [
    { key: 't0', start: 1000, end: 1500, prompt: 'go', answer: 'Wrote `docs/plan.md`.', items: [], edits: [] },
    { key: 't1', start: 2000, end: 2600, prompt: 'run it', answer: 'Running on http://localhost:5173/app', items: [{ k: 'say', text: 'see [notes](docs/notes.md)' }], edits: [{ relPath: 'src/main.go' }, { relPath: 'out/shot.png' }] },
    { key: 't2', start: 3000, end: 3600, prompt: 'fix', answer: 'Fixed `src/util.go`.', items: [], edits: [{ relPath: 'src/util.go' }, { relPath: 'src/other.go' }] },
  ];
  const found = collectTurnMentions(turns, '/repo');
  const at = key => found.filter(m => (m.item.path === key)).map(m => m.at);
  assert.deepEqual(at('docs/plan.md'), [1500]);
  assert.deepEqual(at('docs/notes.md'), [2600]);
  // Code an agent changed is no preview unless the answer names it.
  assert.deepEqual(at('src/main.go'), []);
  assert.deepEqual(at('out/shot.png'), [2600]);
  assert.deepEqual(at('src/util.go'), [3600]);
  assert.deepEqual(at('src/other.go'), []);
  const app = found.find(m => m.item.kind === 'port');
  assert.deepEqual(app.item, { kind: 'port', port: 5173, path: '/app' });
});
