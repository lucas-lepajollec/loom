import test from 'node:test';
import assert from 'node:assert/strict';
import { observeTerminalSize, terminalWriter } from '../next/js/ui/xterm.js';

function scheduler() {
  let seq = 0, observer;
  const frames = new Map(), timers = new Map();
  const drain = queue => {
    const work = [...queue.values()];
    queue.clear();
    for (const fn of work) fn();
  };
  const doc = { hidden: false, dragging: false, body: { classList: { contains: () => doc.dragging } } };
  const env = {
    document: doc,
    requestAnimationFrame(fn) { frames.set(++seq, fn); return seq; },
    cancelAnimationFrame(id) { frames.delete(id); },
    setTimeout(fn) { timers.set(++seq, fn); return seq; },
    clearTimeout(id) { timers.delete(id); },
    ResizeObserver: class {
      constructor(fn) { assert.equal(observer, undefined); observer = fn; }
      observe() {}
      disconnect() { observer = undefined; }
    },
  };
  return { env, frames, timers, tick: () => drain(frames), settle: () => drain(timers), notify: () => observer?.() };
}

test('agent terminal measures once per frame and commits the last usable, settled grid', () => {
  const clock = scheduler(), commits = [];
  const box = { clientWidth: 800, clientHeight: 500 };
  let cols = 90, rows = 25, measurements = 0;
  const fitting = observeTerminalSize(box, () => { measurements++; return { cols, rows }; },
    () => {}, grid => commits.push(grid), clock.env);
  clock.env.document.dragging = true;
  for (let frame = 0; frame < 20; frame++) {
    for (let update = 0; update < 5; update++) { cols++; rows = 30 + frame % 3; clock.notify(); }
    assert.equal(clock.frames.size, 1);
    clock.tick();
    clock.settle();
  }
  assert.equal(measurements, 20);
  assert.deepEqual(commits, []);
  clock.env.document.dragging = false;
  clock.settle();
  assert.deepEqual(commits, [{ cols: 190, rows: 31 }]);

  for (const hidden of [false, true]) {
    cols = hidden ? 100 : 2;
    clock.env.document.hidden = hidden;
    clock.notify();
    clock.tick();
    clock.settle();
  }
  assert.equal(commits.length, 1);
  fitting.request();
  fitting.dispose();
  assert.equal(clock.timers.size + clock.frames.size, 0);
});

test('agent terminal bounds writes per frame and discards a superseded stream on overflow', () => {
  const clock = scheduler(), output = [];
  let complete, overflow = 0;
  const term = { write(text, done) { output.push(text); complete = done; } };
  const writer = terminalWriter(term, () => {}, () => { overflow++; }, clock.env);
  const text = 'a'.repeat(16383) + '🙂' + 'b'.repeat(21000);
  writer.push(text);
  clock.tick();
  assert.deepEqual(output, ['a'.repeat(16383)]);
  writer.push('next');
  clock.tick();
  assert.equal(output.length, 1, 'wait for xterm to finish parsing');
  complete();
  clock.tick();
  assert(output[1].startsWith('🙂'));
  assert(output[1].length <= 16384);

  writer.push('x'.repeat(2 * 1024 * 1024));
  assert.equal(overflow, 1);
  writer.replace('snapshot', () => output.push('reset'), () => output.push('finished'));
  writer.push('live');
  complete();
  clock.tick();
  assert.deepEqual(output.slice(2), ['reset', 'snapshot']);
  complete();
  clock.tick();
  assert.deepEqual(output.slice(2), ['reset', 'snapshot', 'finished', 'live']);
  writer.dispose();
  complete();
  assert.equal(clock.frames.size, 0);
});
