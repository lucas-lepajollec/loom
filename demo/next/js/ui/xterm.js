// xterm.js (MIT, vendor/xterm) n'est chargé qu'à la première page qui l'emploie
// (terminaux, agents), puis partagé.
let xtermReady = null;
export function loadXterm() {
  if (!xtermReady) xtermReady = new Promise((res, rej) => {
    // La feuille de style aussi : mesuré sans elle, le terminal prend une
    // mauvaise géométrie selon l'état du cache.
    const css = document.createElement('link');
    const styled = new Promise(ok => { css.onload = ok; css.onerror = ok; });
    css.rel = 'stylesheet'; css.href = '/next/vendor/xterm/xterm.css';
    document.head.appendChild(css);
    const load = src => new Promise((ok, ko) => { const s = document.createElement('script'); s.src = src; s.onload = ok; s.onerror = ko; document.head.appendChild(s); });
    // Rendu GPU (WebGL), largeurs Unicode 11 (emojis) et
    // écho prédictif (zerolag-input), comme le terminal de Codeman. Un module manquant ne bloque pas le terminal.
    const addons = () => Promise.all(['addon-fit', 'addon-webgl', 'addon-unicode11', 'zerolag-input'].map(n => load('/next/vendor/xterm/' + n + '.js').catch(() => null)));
    Promise.all([styled, load('/next/vendor/xterm/xterm.js').then(addons)])
      .then(() => new Promise(ok => requestAnimationFrame(ok)))
      .then(() => res(window), err => { xtermReady = null; rej(err); });
  });
  return xtermReady;
}

// xterm 5.5 : un rafraîchissement déjà planifié peut lire la taille du rendu
// juste après dispose(), alors que le rendu est retiré ; il garde la dernière taille.
export function disposeTerm(term) {
  if (!term) return;
  const render = term._core?._renderService;
  let size = null;
  try { size = render?.dimensions; } catch (_) {}
  try { term.dispose(); } catch (_) {}
  if (render && size) try { Object.defineProperty(render, 'dimensions', { configurable: true, get: () => size }); } catch (_) {}
}

// A panel can shrink to FitAddon's minimum (2×1) during a layout transition.
// Measure once per animation frame and wait for a usable, settled grid.
export function observeTerminalSize(element, propose, fit, commit, env = globalThis) {
  let frame = 0, timer = 0, current = null, disposed = false;
  const settle = () => {
    timer = 0;
    if (!current || env.document.hidden) return;
    if (frame || env.document.body.classList.contains('cm-dragging')) {
      timer = env.setTimeout(settle, 160);
      return;
    }
    commit(current);
  };
  const measure = () => {
    frame = 0;
    const d = !env.document.hidden && element.clientWidth && element.clientHeight && propose();
    const next = d && Number.isInteger(d.cols) && Number.isInteger(d.rows) && d.cols >= 12 && d.rows >= 4
      ? { cols: Math.min(d.cols, 500), rows: Math.min(d.rows, 200) } : null;
    const changed = next?.cols !== current?.cols || next?.rows !== current?.rows;
    current = next;
    fit(current);
    if (changed) {
      env.clearTimeout(timer);
      timer = current ? env.setTimeout(settle, 160) : 0;
    }
  };
  const schedule = () => {
    if (!disposed && !frame) frame = env.requestAnimationFrame(measure);
  };
  const request = () => {
    schedule();
    env.clearTimeout(timer);
    timer = env.setTimeout(settle, 160);
  };
  const observer = new env.ResizeObserver(schedule);
  observer.observe(element);
  schedule();
  return {
    schedule, request,
    dispose() {
      disposed = true;
      observer.disconnect();
      env.cancelAnimationFrame(frame);
      env.clearTimeout(timer);
    },
  };
}

export function viewportOffset(term) {
  const { baseY, viewportY } = term.buffer.active;
  return baseY - viewportY;
}

export function restoreViewport(term, offset) {
  if (!offset) term.scrollToBottom();
  else term.scrollToLine(Math.max(0, term.buffer.active.baseY - offset));
}

// Pump at most one bounded write per frame and wait for xterm to parse it.
// If the consumer falls behind, the caller replaces the stream with a fresh
// screen, since dropping arbitrary bytes can split an escape sequence.
export function terminalWriter(term, onWrite, overflow, env = globalThis) {
  const chunkSize = 16 * 1024, bulkSize = 512 * 1024, limit = 2 * 1024 * 1024;
  let live = '', snapshot = null, paused = false, writing = false, frame = 0, disposed = false;
  const schedule = () => {
    if (!disposed && !paused && !writing && !frame && (snapshot || live)) frame = env.requestAnimationFrame(flush);
  };
  function flush() {
    frame = 0;
    if (snapshot?.start) {
      snapshot.start();
      snapshot.start = null;
    }
    const source = snapshot ? snapshot.text : live;
    // A hidden first paint can go in large writes: nobody watches it scroll.
    let end = Math.min(snapshot?.bulk ? bulkSize : chunkSize, source.length);
    // Keep a UTF-16 surrogate pair together at the write boundary.
    if (end < source.length && source.charCodeAt(end - 1) >= 0xd800 && source.charCodeAt(end - 1) <= 0xdbff) end--;
    if (snapshot) snapshot.text = source.slice(end);
    else live = source.slice(end);
    const complete = () => {
      writing = false;
      if (disposed) return;
      if (snapshot && !snapshot.start && !snapshot.text) {
        const { finish } = snapshot;
        snapshot = null;
        finish?.();
      }
      onWrite();
      schedule();
    };
    if (end) {
      writing = true;
      term.write(source.slice(0, end), complete);
    } else complete();
  }
  return {
    push(text) {
      if (live.length + text.length > limit) {
        live = '';
        overflow();
        return;
      }
      live += text;
      schedule();
    },
    pause() {
      live = '';
      snapshot = null;
      paused = true;
      env.cancelAnimationFrame(frame);
      frame = 0;
    },
    replace(text, start, finish, keepLive = false, bulk = false) {
      if (!keepLive) live = '';
      snapshot = { text, start, finish, bulk };
      paused = false;
      schedule();
    },
    dispose() {
      disposed = true;
      env.cancelAnimationFrame(frame);
      live = '';
      snapshot = null;
    },
  };
}
