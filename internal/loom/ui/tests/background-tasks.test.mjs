import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import htm from '../next/vendor/htm.mjs';
import { visibleConnection } from '../next/js/core/poll.js';
import { duration } from '../next/js/features/conversation/turns.js';

const source = fs.readFileSync(new URL('../next/js/features/conversation/background.js', import.meta.url), 'utf8');
const settle = () => new Promise(resolve => setImmediate(resolve));
const task = { id: 'shell', command: 'npm run dev', startedAt: 1000, kind: 'shell' };

function mount(read) {
  let state = null, effect, previous, cleanup;
  const timers = new Map(), listeners = new Map();
  const env = {
    AbortController,
    document: {
      hidden: false,
      addEventListener: (name, fn) => listeners.set(name, fn),
      removeEventListener: name => listeners.delete(name),
    },
    setTimeout(fn, delay) {
      assert.equal(delay, 3000);
      const id = Symbol();
      timers.set(id, fn);
      return id;
    },
    clearTimeout: id => timers.delete(id),
  };
  const context = {
    Date: { now: () => 11_000 },
    html: htm.bind((type, props, ...children) => ({ type, props, children })),
    t: (key, params) => params ? `${key} ${params.n}` : key,
    duration,
    visibleConnection: (fn, delay) => visibleConnection(fn, delay, env),
    api: { backgroundTasks: read },
    useState: () => [state, next => { state = typeof next === 'function' ? next(state) : next; }],
    useEffect: (fn, deps) => {
      if (!previous || deps.some((dep, i) => dep !== previous[i])) {
        previous = deps;
        effect = fn;
      }
    },
  };
  vm.runInNewContext(source.replace(/^import .*;\n/gm, '').replace(/^export /gm, ''), context);
  return {
    timers,
    render(live) {
      const wrapper = context.BackgroundTasks({ sessionId: 'fixture', live });
      assert.equal(wrapper.props.key, 'fixture');
      const view = wrapper.type(wrapper.props);
      if (effect) {
        cleanup?.();
        cleanup = effect();
        effect = null;
      }
      return view;
    },
    visible(value) {
      env.document.hidden = !value;
      listeners.get('visibilitychange')?.();
    },
    unmount: () => cleanup?.(),
  };
}

test('known tasks keep polling after the session goes idle and pause when hidden', async () => {
  const replies = [[task], [task], []];
  const calls = [];
  const app = mount(async (id, opts) => {
    calls.push({ id, signal: opts.signal });
    return { tasks: replies.shift() };
  });
  assert.equal(app.render(true), null);
  await settle();
  const view = app.render(false);
  assert.equal(view.type, 'details');
  assert.equal(view.children[0].type, 'summary');
  const markup = JSON.stringify(view);
  for (const text of ['conv.background.count 1', 'npm run dev', 'conv.background.shell', '10 s']) {
    assert.ok(markup.includes(text));
  }
  assert.equal(calls[0].id, 'fixture');
  assert.equal(app.timers.size, 1);
  app.visible(false);
  assert.equal(app.timers.size, 0);
  assert.equal(calls.length, 1);
  app.visible(true);
  await settle();
  assert.equal(calls.length, 2);
  app.timers.values().next().value();
  await settle();
  assert.equal(calls.length, 3);
  assert.equal(app.render(false), null);
  assert.equal(app.timers.size, 0);
  assert.equal(calls[2].signal.aborted, true);
});

test('a live session checks an empty list and drops responses after hiding or unmounting', async () => {
  const pending = [];
  let first = true;
  const app = mount(async (_id, { signal }) => {
    if (first) {
      first = false;
      return { tasks: [] };
    }
    return new Promise(resolve => { pending.push({ resolve, signal }); });
  });
  app.render(true);
  await settle();
  assert.equal(app.render(true), null);
  assert.equal(app.timers.size, 1);
  app.timers.values().next().value();
  app.visible(false);
  assert.equal(pending[0].signal.aborted, true);
  app.visible(true);
  pending[0].resolve({ tasks: [task] });
  await settle();
  assert.equal(app.render(true), null);
  app.unmount();
  pending[1].resolve({ tasks: [task] });
  await settle();
  assert.equal(pending[1].signal.aborted, true);
  assert.equal(app.render(true), null);
  assert.equal(app.timers.size, 0);
});
