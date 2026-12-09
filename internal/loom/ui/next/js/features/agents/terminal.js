import { extractUrlsFromText } from './panel-helpers.js';
import { mergePreviewUrls } from './panel-state.js';
import { lt } from './labels.js';
import { t } from '../../core/i18n.js';
import { html, useEffect, useRef, useState, cls } from '../../core/lib.js';
import { visibleConnection } from '../../core/poll.js';
import { loadXterm, disposeTerm, observeTerminalSize, terminalWriter, viewportOffset, restoreViewport } from '../../ui/xterm.js';
import { Icon } from '../../ui/icons.js';
import { api, sendPrompt, terminalClientId } from './client.js';
import { agents } from './store.js';
import { agentDraftKey } from './actions.js';
import { toast } from '../../ui/dialog.js';
import { filesOf, hasFiles, quotePath, uploadFiles } from './attach.js';
import {
  panelState, previewFor, openPreview, mergeDetectedDocs,
  normalizeSessionPath, extractFilesFromText, findFileLinksInLine,
} from './panel-state.js';

const cssVar = n => getComputedStyle(document.documentElement).getPropertyValue(n).trim();
// Mêmes seuils que Codeman (MobileDetection.getDeviceType) : il refuse la taille
// d'un téléphone ou d'une tablette tant qu'un ordinateur est actif.
const viewport = () => innerWidth < 600 ? 'mobile' : innerWidth < 768 ? 'tablet' : 'desktop';

// xterm mesure la largeur d'un caractère une fois, à sa création. La police
// du terminal (Geist Mono) est en font-display: swap : mesurée sur la police
// de secours, plus étroite, elle donne trop de colonnes et le texte déborde du
// panneau quand la vraie police arrive. On l'attend (borné), et on re-mesure
// si elle arrive après.
async function fontsReady(size, signal) {
  const fam = cssVar('--mono').split(',')[0].trim() || 'monospace';
  if (!document.fonts?.load || signal.aborted) return;
  let timeout, finish;
  const deadline = new Promise(resolve => {
    finish = resolve;
    timeout = setTimeout(finish, 3000);
    signal.addEventListener('abort', finish, { once: true });
  });
  const wait = Promise.all([document.fonts.load(`${size}px ${fam}`), document.fonts.load(`bold ${size}px ${fam}`)]).catch(() => {});
  try { await Promise.race([wait, deadline]); }
  finally { clearTimeout(timeout); signal.removeEventListener('abort', finish); }
}

export function theme() {
  // Téléphone : le terminal prend le fond de l'écran, sans bande plus claire.
  const bg = cssVar(viewport() === 'mobile' ? '--bg' : '--bg-2') || '#0c0c0e';
  return {
    background: bg, foreground: cssVar('--text') || '#ededef', cursor: cssVar('--text-2') || '#a1a1aa',
    cursorAccent: bg, selectionBackground: 'rgba(127,127,127,.32)',
  };
}

// fit : ajuste la grille au panneau ; sinon le terminal garde la géométrie
// courante du pane (mosaïque en lecture, plusieurs clients).
// Chargement de l'écran, comme l'interface officielle : l'historique tmux
// rendu (borné en lignes et en octets) plutôt que le seul cadre visible ; un
// shell dans un écran alternatif (vim, less, tmux imbriqué) garde
// l'enregistrement brut.
// Téléphone, comme Codeman : on tape dans le terminal lui-même, et une barre
// de touches apparaît au-dessus du clavier tant qu'il est ouvert sur ce
// terminal (Ctrl à un coup, Esc, Tab, flèches, fermer le clavier).
const KEYS = [['Esc', '\x1b'], ['Tab', '\t'], ['↑', '\x1b[A'], ['↓', '\x1b[B'], ['←', '\x1b[D'], ['→', '\x1b[C']];
function Accessory({ send, ctrl, setCtrl, dismiss, persistent, connected }) {
  // pointerdown sans effet par défaut : le terminal garde le clavier.
  const keep = e => e.preventDefault();
  // Le libellé est dans un <span> : sur téléphone, la pastille visible reste
  // petite et le bouton garde une zone de toucher de 44 px.
  return html`<div class="cm-acc" role="toolbar" aria-label=${t('agents.acc.label')}>
    ${persistent && html`<button type="button" class="cm-acc-break" disabled=${!connected} onPointerDown=${keep} onClick=${() => { setCtrl(false); send('\x03'); }}><span>${t('mobile.key_ctrl_c')}</span></button>`}
    ${KEYS.slice(0, 2).map(([label, seq], i) => html`<button type="button" key=${label} disabled=${!connected}
      onPointerDown=${keep} onClick=${() => { setCtrl(false); send(seq); }}><span>${i === 0 ? t('mobile.key_esc') : t('mobile.key_tab')}</span></button>`)}
    <button type="button" class=${cls(ctrl && 'on')} aria-pressed=${String(ctrl)} title=${t('agents.acc.ctrl')} disabled=${!connected} onPointerDown=${keep} onClick=${() => setCtrl(!ctrl)}><span>${t('mobile.key_ctrl')}</span></button>
    ${KEYS.slice(2).map(([label, seq]) => html`<button type="button" key=${label} disabled=${!connected}
      onPointerDown=${keep} onClick=${() => { setCtrl(false); send(seq); }}><span>${label}</span></button>`)}
    ${dismiss && html`<button type="button" class="cm-acc-hide" aria-label=${t('agents.acc.hide')} title=${t('agents.acc.hide')} onPointerDown=${keep} onClick=${dismiss}><${Icon} n="chevron" /></button>`}
  </div>`;
}
// Ctrl à un coup : la lettre tapée ensuite devient son octet de contrôle.
const ctrlByte = ch => { const c = ch.toUpperCase().charCodeAt(0); return c >= 64 && c <= 95 ? String.fromCharCode(c - 64) : ch === ' ' ? '\x00' : ch === '?' ? '\x7f' : ch; };

const TAIL = 1024 * 1024;
const glOff = () => { try { return sessionStorage.getItem('loom.term.nogl') === '1'; } catch (_) { return false; } };
const markGlOff = () => { try { sessionStorage.setItem('loom.term.nogl', '1'); } catch (_) {} };
const historyQuery = (shell, lines) => `full=1&tail=${TAIL}&lines=${lines}` + (shell ? '&alt=recording' : '');
const validGrid = (cols, rows) => Number.isInteger(cols) && Number.isInteger(rows) && cols > 0 && rows > 0;

export function AgentTerminal({ sessionId, mode = '', workingDir = '', shell = false, fit = true, fontSize = 13, focus = false, readOnly = false, scrollback = 20000, onState, phoneControls = false }) {
  const box = useRef(), termRef = useRef(), workingDirRef = useRef(workingDir);
  workingDirRef.current = workingDir;
  const [state, setState] = useState('connecting');
  const [busy, setBusy] = useState(false);
  const [over, setOver] = useState(false);
  // Taille imposée par un autre écran, plus grande que ce panneau.
  const [foreign, setForeignState] = useState(false);
  const reclaimRef = useRef(null), inputRef = useRef(null), ctrlRef = useRef(false), focusRef = useRef(focus);
  focusRef.current = focus;
  const phone = phoneControls || viewport() === 'mobile';
  const [typing, setTyping] = useState(false);
  // CLI en plein écran : il garde lui-même son historique, la barre de
  // défilement locale n'aurait presque rien à faire défiler.
  const [fullscreen, setFullscreen] = useState(false);
  const [ctrl, setCtrlState] = useState(false);
  const setCtrl = v => { ctrlRef.current = v; setCtrlState(v); };
  const report = s => { setState(s); onState && onState(s); };
  useEffect(() => {
    const listeners = new AbortController();
    const { signal } = listeners;
    const listen = (target, type, fn, options) => target?.addEventListener?.(type, fn, { ...options, signal });
    const native = agents.get().conn.backend === 'loom';
    let term, ws, sizing, writer, stopConn, stopScroll, alive = true, scanTimer, rendererFrame, viewportFrame, hollow = false, painted = false;
    let desired, requested, synced = false, isForeign = false;
    const setForeign = v => { if (v !== isForeign) { isForeign = v; setForeignState(v); } };
    const updateForeign = () => setForeign(viewport() === 'desktop' && !!desired && term.cols > desired.cols);
    (async () => {
      const w = await loadXterm();
      const size = viewport() === 'mobile' ? Math.min(fontSize, 10) : fontSize;
      await fontsReady(size, signal);
      if (!alive) return;
      const el = box.current;
      const light = document.documentElement.dataset.theme === 'light';
      term = new w.Terminal({
        fontFamily: cssVar('--mono') || 'monospace', fontSize: size, lineHeight: 1.18, letterSpacing: 0, cursorBlink: false,
        cursorStyle: 'bar', scrollback, allowProposedApi: true, convertEol: false, minimumContrastRatio: light ? 4.5 : 1,
        disableStdin: readOnly, theme: theme(),
        // Hyperliens OSC 8 émis par les CLI (Antigravity, Claude, Codex…) :
        // les liens file:// ou chemins locaux ouvrent l'onglet Aperçu.
        linkHandler: {
          activate(_ev, uri) {
            const rel = normalizeSessionPath(uri, workingDirRef.current);
            if (rel) { openPreview(sessionId, rel); return; }
            if (/^https?:\/\//i.test(uri)) window.open(uri, '_blank', 'noopener,noreferrer');
          },
        },
      });
      termRef.current = term;
      // Liens cliquables sur les chemins de fichiers imprimés en texte brut dans
      // le terminal (y compris sur plusieurs lignes enveloppées).
      term.registerLinkProvider?.({
        provideLinks(bufferLineNumber, callback) {
          try {
            const buf = term.buffer?.active;
            if (!buf) { callback(undefined); return; }
            let first = bufferLineNumber - 1;
            while (first > 0 && buf.getLine(first)?.isWrapped) first--;
            const segs = [];
            let full = '';
            for (let row = first; row < buf.length; row++) {
              const line = buf.getLine(row);
              if (!line) break;
              if (row > first && !line.isWrapped) break;
              const nextLine = buf.getLine(row + 1);
              const str = line.translateToString(!(nextLine && nextLine.isWrapped));
              segs.push({ y: row + 1, offset: full.length, len: str.length });
              full += str;
            }
            const known = previewFor(panelState.get(), sessionId).detected;
            const matches = findFileLinksInLine(full, workingDirRef.current, known);
            if (!matches.length) { callback(undefined); return; }
            const toXY = idx => {
              const clamped = Math.max(0, Math.min(idx, Math.max(0, full.length - 1)));
              for (let i = segs.length - 1; i >= 0; i--) {
                const seg = segs[i];
                if (clamped >= seg.offset) return { x: (clamped - seg.offset) + 1, y: seg.y };
              }
              return { x: 1, y: bufferLineNumber };
            };
            callback(matches.map(m => ({
              range: { start: toXY(m.start), end: toXY(Math.max(m.start, m.end - 1)) },
              text: m.raw,
              activate() { openPreview(sessionId, m.path); },
            })));
          } catch (_) { callback(undefined); }
        },
      });
      // Détection automatique des fichiers cités par le CLI (liens OSC 8 et
      // chemins dans les dernières lignes du buffer) pour faire apparaître
      // l'onglet et le bouton Aperçu sans intervention manuelle.
      const oscUris = [];
      term.parser.registerOscHandler(8, data => {
        const separator = data.indexOf(';');
        if (separator >= 0 && separator < data.length - 1) {
          oscUris.push(data.slice(separator + 1));
          if (oscUris.length > 32) oscUris.shift();
        }
        return false;
      });
      const scanDocs = () => {
        scanTimer = 0;
        if (!alive || !term?.buffer?.active) return;
        try {
          const buf = term.buffer.active;
          const total = buf.length;
          const start = Math.max(0, total - 160);
          const logical = [];
          for (let i = start; i < total; i++) {
            const line = buf.getLine(i);
            if (!line) continue;
            const nextLine = buf.getLine(i + 1);
            const str = line.translateToString(!(nextLine && nextLine.isWrapped));
            if (line.isWrapped && logical.length) logical[logical.length - 1] += str;
            else logical.push(str);
          }
          mergePreviewUrls(sessionId, extractUrlsFromText([...oscUris, ...logical].join('\n')));
          const found = extractFilesFromText(logical.join('\n'), workingDirRef.current, oscUris);
          if (found.length) mergeDetectedDocs(sessionId, found);
        } catch (_) {}
      };
      const scheduleScan = () => {
        if (!alive) return;
        clearTimeout(scanTimer);
        scanTimer = setTimeout(scanDocs, 450);
      };
      const fitAddon = new w.FitAddon.FitAddon();
      term.loadAddon(fitAddon);
      // Caché jusqu'au premier dessin : l'historique s'écrit hors de la vue,
      // qui apparaît déjà en bas au lieu de défiler depuis le haut. Filet :
      // un flux qui ne répond pas ne laisse pas l'écran vide.
      el.classList.add('cm-term-painting');
      setTimeout(() => el.classList.remove('cm-term-painting'), 4000);
      term.open(el);
      let webgl;
      if (w.WebglAddon && !glOff()) {
        const fallback = () => {
          if (!webgl || rendererFrame) return;
          markGlOff();
          rendererFrame = requestAnimationFrame(() => {
            rendererFrame = 0;
            webgl?.dispose();
            webgl = null;
            term.refresh(0, term.rows - 1);
            sizing?.schedule();
          });
        };
        try {
          webgl = new w.WebglAddon.WebglAddon();
          term.loadAddon(webgl);
          webgl.onContextLoss(fallback);
          listen(el, 'webglcontextlost', fallback, { capture: true });
        } catch (_) {
          webgl?.dispose();
          webgl = null;
        }
      }
      if (w.Unicode11Addon) try { term.loadAddon(new w.Unicode11Addon.Unicode11Addon()); term.unicode.activeVersion = '11'; } catch (_) {}
      let predictor;
      if (!readOnly && w.XtermZerolagInput?.PredictiveEchoAddon) {
        try {
          predictor = new w.XtermZerolagInput.PredictiveEchoAddon();
          term.loadAddon(predictor);
        } catch (_) { predictor = null; }
      }
      const alignPaneBottom = () => {
        const bottom = el.scrollHeight - el.clientHeight;
        if (el.scrollTop !== bottom) el.scrollTop = bottom;
      };
      const applySize = (cols, rows, preserve = true) => {
        if (!validGrid(cols, rows) || (cols === term.cols && rows === term.rows)) return;
        const offset = viewportOffset(term);
        term.resize(cols, rows);
        webgl?.clearTextureAtlas();
        alignPaneBottom();
        if (preserve) restoreViewport(term, offset);
      };
      let paneKnown = false, forceResize = false;
      const sendResize = d => {
        if (!fit || !synced || ws?.readyState !== 1) return;
        if (requested?.cols === d.cols && requested?.rows === d.rows && !forceResize) return;
        ws.send(JSON.stringify({ t: 'z', c: d.cols, r: d.rows, v: viewport(), ...(forceResize ? { f: true } : {}) }));
        requested = d;
        forceResize = false;
      };
      sizing = observeTerminalSize(el, () => fitAddon.proposeDimensions(), d => {
        desired = d;
        // A live TUI addresses cells in the pane's grid. The browser only
        // changes that grid when the backend confirms the actual size.
        if (fit && !paneKnown && d) applySize(d.cols, d.rows);
        if (d) alignPaneBottom();
        updateForeign();
      }, sendResize);
      listen(document.fonts, 'loadingdone', () => {
        const fam = term.options.fontFamily;
        term.options.fontFamily = fam + ' ';
        term.options.fontFamily = fam;
        sizing.schedule();
      });
      let retryConnection;
      writer = terminalWriter(term, scheduleScan, () => retryConnection?.());
      const paint = (screen, keepLive, done) => {
        const cols = Number.isInteger(screen.cols) && screen.cols > 0 ? screen.cols : term.cols;
        const rows = Number.isInteger(screen.rows) && screen.rows > 0 ? screen.rows : term.rows;
        paneKnown = true;
        let offset;
        const first = !painted;

        writer.replace(screen.data || '', () => {
          cancelAnimationFrame(viewportFrame);
          offset = viewportOffset(term);
          predictor?.clearPredictions();
          oscUris.length = 0;
          term.reset();
          applySize(cols, rows, false);
          updateForeign();
        }, () => {
          restoreViewport(term, offset);
          // xterm updates the DOM scrollbar on a frame after reset. Restore
          // after that update as well so its scroll event cannot win.
          viewportFrame = requestAnimationFrame(() => restoreViewport(term, offset));
          hollow = screen.history === 0;
          setFullscreen(hollow && !shell);
          if (first) {
            painted = true;
            requestAnimationFrame(() => el.classList.remove('cm-term-painting'));
          }
          done?.();
        }, keepLive, first);
      };

      if (term.textarea) for (const [k, v] of [['autocorrect', 'off'], ['autocapitalize', 'off'], ['autocomplete', 'off'], ['spellcheck', 'false']]) term.textarea.setAttribute(k, v);
      if (phone && !readOnly) {
        listen(term.textarea, 'focus', () => setTyping(true));
        listen(term.textarea, 'blur', () => { setTyping(false); setCtrl(false); });
      }
      const canSend = () => !readOnly && synced && ws?.readyState === 1;
      const sendInput = d => {
        if (!canSend()) return false;
        ws.send(JSON.stringify({ t: 'i', d }));
        return true;
      };
      let lastClaim = 0;
      const reclaim = (force = false) => {
        if (!fit || !canSend() || !desired || (desired.cols === term.cols && desired.rows === term.rows)) return;
        const now = Date.now();
        if (!force && now - lastClaim < 2000) return;
        lastClaim = now;
        requested = null;
        forceResize ||= force;
        sizing.request();
      };
      reclaimRef.current = () => reclaim(true);

      let retryDelay = 500;
      stopConn = visibleConnection(owner => {
        report('connecting');
        const proto = location.protocol === 'https:' ? 'wss://' : 'ws://';
        const history = historyQuery(shell, scrollback);
        const query = 'cid=' + encodeURIComponent(terminalClientId()) + (native ? '&sync=1&' + history : '');
        const socket = new WebSocket(proto + location.host + '/api/codeman/ws/' + encodeURIComponent(sessionId) + '?' + query);
        ws = socket;
        synced = false;
        requested = null;
        forceResize = false;
        writer.pause();
        let http, redraw, watchdog, readyAt;
        const retry = () => {
          if (!owner.alive()) return;
          if (readyAt && Date.now() - readyAt >= 30000) retryDelay = 500;
          report('disconnected');
          owner.retry();
        };
        retryConnection = retry;
        const watch = ms => {
          clearTimeout(watchdog);
          watchdog = setTimeout(retry, ms);
        };
        watch(12000);
        const ready = () => {
          if (!owner.alive() || socket.readyState !== 1 || synced) return;
          synced = true;
          readyAt = Date.now();
          report('open');
          sizing.request();
          if (focusRef.current && !readOnly && !phone) term.focus();
        };
        const capture = async (closed = false, geometry) => {
          http?.abort();
          const request = new AbortController();
          http = request;
          if (!closed) writer.pause();
          try {
            const r = await api.terminal(sessionId, history, { signal: request.signal, timeout: 8000 });
            if (!owner.alive() || request.signal.aborted) return;
            paint({ data: r?.terminalBuffer, cols: r?.captureCols ?? geometry?.c, rows: r?.captureRows ?? geometry?.r,
              history: r?.paneHistoryLines }, !closed, ready);
          } catch (_) {
            if (!closed && !request.signal.aborted) retry();
          }
        };
        socket.onopen = () => {
          if (!owner.alive()) return;
          if (native) watch(12000);
          else { clearTimeout(watchdog); capture(); }
        };
        socket.onmessage = e => {
          if (!owner.alive() || typeof e.data !== 'string') return;
          let m; try { m = JSON.parse(e.data); } catch (_) { return; }
          if (native) watch(35000);
          if (m.t === 'o' && typeof m.d === 'string') writer.push(m.d);
          else if (m.t === 's' && native && typeof m.d === 'string' && validGrid(m.c, m.r)) {
            paint({ data: m.d, cols: m.c, rows: m.r, history: m.h }, false, ready);
          } else if (m.t === 'c') {
            writer.replace('', () => term.clear());
          } else if (!native && m.t === 'r') {
            clearTimeout(redraw);
            capture();
          } else if (!native && m.t === 'zc' && validGrid(m.c, m.r) && (m.c !== term.cols || m.r !== term.rows)) {
            clearTimeout(redraw);
            redraw = setTimeout(() => capture(false, m), 200);
          }
        };
        // Reset backoff only after a stable connection, so a busy pane or an
        // upstream that accepts and then closes cannot cause a retry loop.
        socket.onclose = e => {
          if (!owner.alive()) return;
          clearTimeout(watchdog);
          clearTimeout(redraw);
          synced = false;
          if (e.code === 4009 || e.code === 4004) {
            report(e.code === 4009 ? 'exited' : 'missing');
            if (e.code === 4009) capture(true);
            return;
          }
          if (e.code === 4010) return;
          if (e.code === 4003 || e.code === 1008) { report('error'); return; }
          retry();
        };
        return () => {
          clearTimeout(watchdog);
          clearTimeout(redraw);
          http?.abort();
          writer.pause();
          ws = null;
          synced = false;
          retryConnection = null;
          socket.onopen = socket.onmessage = socket.onclose = null;
          socket.close();
        };
      }, () => {
        const delay = retryDelay;
        retryDelay = Math.min(15000, retryDelay * 2);
        return delay;
      });
      // Ctrl+V (Cmd+V) reste au navigateur : son collage apporte le texte ou
      // l'image, et le CLI ne reçoit pas ^V (Claude Code lirait alors le
      // presse-papiers du serveur : « No image found in clipboard »).
      term.attachCustomKeyEventHandler(ev => !(ev.type === 'keydown' && (ev.ctrlKey || ev.metaKey) && !ev.altKey && ev.key.toLowerCase() === 'v'));
      // Le terminal où l'on clique reprend sa taille (plusieurs écrans
      // partagent le même pane ; Codeman suit le dernier qui la demande).
      listen(term.textarea, 'focus', () => reclaim());
      term.onData(d => {
        if (!canSend()) return;
        reclaim();
        if (ctrlRef.current && d.length === 1) { d = ctrlByte(d); setCtrl(false); }
        if (predictor) {
          const cps = Array.from(d);
          if (cps.length === 1) { const cp = cps[0].codePointAt(0); if (cp === 0x7f) predictor.predictBackspace(); else if (cp >= 0x20) predictor.predictChar(d); else predictor.clearPredictions(); }
          else predictor.clearPredictions();
        }
        sendInput(d);
      });
      const onBack = () => { if (!document.hidden) sizing.schedule(); };
      listen(el, 'pointerdown', () => reclaim());
      listen(window, 'focus', onBack);
      listen(document, 'visibilitychange', onBack);
      inputRef.current = d => {
        if (!canSend()) return false;
        reclaim();
        predictor?.clearPredictions();
        return sendInput(d);
      };
      // Une image collée ou un fichier déposé part vers Codeman ; son chemin
      // est tapé dans le terminal, comme dans l'interface officielle.
      const attach = async files => {
        if (readOnly || !files.length) return;
        setBusy(true);
        try {
          const paths = await uploadFiles(sessionId, files);
          if (!alive) return;
          sendInput(paths.map(quotePath).join(' ') + ' ');
          term.focus();
        } catch (e) { if (alive) toast(e.message, 'err'); }
        finally { if (alive) setBusy(false); }
      };
      const onPaste = e => { const files = filesOf(e.clipboardData); if (files.length) { e.preventDefault(); e.stopPropagation(); attach(files); } };
      const onOver = e => { if (hasFiles(e) && !readOnly) { e.preventDefault(); e.dataTransfer.dropEffect = 'copy'; setOver(true); } };
      const onLeave = e => { if (!el.contains(e.relatedTarget)) setOver(false); };
      const onDrop = e => { setOver(false); if (!hasFiles(e) || readOnly) return; e.preventDefault(); e.stopPropagation(); attach(filesOf(e.dataTransfer)); };
      // Défilement. Tout passe par ici, comme dans l'interface officielle :
      // après un rechargement de l'écran, la molette de xterm peut ne plus
      // répondre. Un CLI plein écran (Claude Code) garde l'historique de sa
      // conversation et le fait défiler lui-même : Claude reçoit des molettes
      // SGR au point visé, les autres CLI des pages (PageUp/PageDown). Sinon,
      // c'est l'historique local de xterm qui défile. Maj+molette force le
      // local ; un programme qui suit la souris ou l'écran alternatif d'un
      // shell (vim, less) gardent le comportement de xterm.
      let travel = 0, local = 0, pending = 0, frame = 0, lastSend = 0, point = { x: 0, y: 0 };
      const ownsWheel = () => {
        const tracking = term.modes?.mouseTrackingMode;
        return !(tracking && tracking !== 'none') && term.buffer.active.type !== 'alternate';
      };
      // Le défilement va-t-il au CLI (plein écran, sans historique local) ?
      const toCli = () => !readOnly && !shell && (hollow || term.buffer.active.baseY === 0);
      // Molette envoyée au programme : en événements souris (SGR) pour Claude
      // et pour tout programme qui suit déjà la souris, sinon en pages.
      const sgr = () => mode === 'claude' || (term.modes?.mouseTrackingMode && term.modes.mouseTrackingMode !== 'none');
      const scrollCli = (lines, x, y) => {
        const screen = el.querySelector('.xterm-screen').getBoundingClientRect();
        const cellH = screen.height / term.rows, cellW = screen.width / term.cols;
        travel += lines;
        if (sgr()) {
          const n = Math.trunc(travel);
          if (!n) return;
          travel -= n;
          const col = Math.min(term.cols, Math.max(1, Math.floor((x - screen.left) / cellW) + 1));
          const row = Math.min(term.rows, Math.max(1, Math.floor((y - screen.top) / cellH) + 1));
          sendInput(`\x1b[<${n < 0 ? 64 : 65};${col};${row}M`.repeat(Math.min(Math.abs(n), 5)));
        } else {
          const page = Math.max(2, Math.round(term.rows / 2));
          const pages = Math.trunc(travel / page);
          if (!pages) return;
          travel -= pages * page;
          sendInput((pages < 0 ? '\x1b[5~' : '\x1b[6~').repeat(Math.min(Math.abs(pages), 4)));
        }
      };
      // Les mouvements s'accumulent et partent une fois par image (au plus
      // toutes les 40 ms vers le CLI, qui redessine à chaque envoi).
      const flush = () => {
        frame = 0;
        if (!pending) return;
        if (!ownsWheel() || toCli()) {
          if (Date.now() - lastSend < 40) { frame = requestAnimationFrame(flush); return; }
          lastSend = Date.now();
          const n = pending; pending = 0;
          scrollCli(n, point.x, point.y);
        } else {
          local += pending; pending = 0;
          const n = Math.trunc(local);
          if (n) { local -= n; term.scrollLines(n); }
        }
      };
      const queue = (lines, x, y, forceLocal) => {
        if (forceLocal) { local += lines; const n = Math.trunc(local); if (n) { local -= n; term.scrollLines(n); } return; }
        pending += lines; point = { x, y };
        if (!frame) frame = requestAnimationFrame(flush);
      };
      const cellHeight = () => el.querySelector('.xterm-screen').getBoundingClientRect().height / term.rows || 16;
      const onWheel = ev => {
        reclaim();
        if (ev.ctrlKey || Math.abs(ev.deltaX) > Math.abs(ev.deltaY) || !ownsWheel()) return;
        ev.preventDefault(); ev.stopPropagation();
        const lines = ev.deltaMode === 1 ? ev.deltaY : ev.deltaMode === 2 ? ev.deltaY * term.rows : ev.deltaY / cellHeight();
        queue(lines, ev.clientX, ev.clientY, ev.shiftKey);
      };
      // Au doigt : un glissement vertical défile (CLI ou historique local) et
      // continue sur son élan ; un glissement horizontal reste au panneau
      // (terminal plus large que l'écran quand un ordinateur fixe la taille).
      let touch = null, glide = 0;
      const stopGlide = () => { cancelAnimationFrame(glide); glide = 0; };
      const onTouchStart = ev => {
        stopGlide();
        const t0 = ev.touches[0];
        touch = ev.touches.length === 1 && !readOnly ? { x: t0.clientX, y: t0.clientY, axis: '', v: 0, at: performance.now() } : null;
      };
      const onTouchMove = ev => {
        if (!touch) return;
        const t1 = ev.touches[0], dx = t1.clientX - touch.x, dy = t1.clientY - touch.y;
        if (!touch.axis) { if (Math.abs(dx) < 6 && Math.abs(dy) < 6) return; touch.axis = Math.abs(dy) > Math.abs(dx) ? 'y' : 'x'; }
        // touch-action:none : le navigateur ne fait rien, le geste est à nous.
        ev.preventDefault(); ev.stopPropagation();
        if (touch.axis === 'x') { el.scrollLeft -= dx; touch.x = t1.clientX; touch.y = t1.clientY; return; }
        const now = performance.now(), lines = -dy / cellHeight();
        touch.v = 0.8 * (lines / Math.max(1, now - touch.at)) + 0.2 * touch.v;
        touch.at = now;
        queue(lines, t1.clientX, t1.clientY);
        touch.x = t1.clientX; touch.y = t1.clientY;
      };
      const onTouchEnd = () => {
        if (touch?.axis === 'y' && Math.abs(touch.v) > 0.01) {
          let v = touch.v, last = performance.now();
          const { x, y } = touch;
          const step = now => {
            const dt = now - last; last = now;
            queue(v * dt, x, y);
            v *= Math.pow(0.94, dt / 16);
            glide = Math.abs(v) > 0.004 ? requestAnimationFrame(step) : 0;
          };
          glide = requestAnimationFrame(step);
        }
        touch = null;
      };
      listen(el, 'touchstart', onTouchStart, { passive: true, capture: true });
      listen(el, 'touchmove', onTouchMove, { passive: false, capture: true });
      listen(el, 'touchend', onTouchEnd);
      listen(el, 'touchcancel', () => { touch = null; stopGlide(); });
      listen(el, 'wheel', onWheel, { capture: true, passive: false });
      listen(el, 'paste', onPaste, { capture: true });
      listen(el, 'dragover', onOver);
      listen(el, 'dragleave', onLeave);
      listen(el, 'drop', onDrop, { capture: true });
      stopScroll = () => { stopGlide(); cancelAnimationFrame(frame); };
    })().catch(() => { if (alive) report('error'); });
    return () => {
      alive = false;
      listeners.abort();
      stopConn?.();
      sizing?.dispose();
      writer?.dispose();
      stopScroll?.();
      clearTimeout(scanTimer);
      cancelAnimationFrame(rendererFrame);
      cancelAnimationFrame(viewportFrame);
      termRef.current = inputRef.current = reclaimRef.current = null;
      disposeTerm(term);
    };
  }, [sessionId, readOnly, fit, fontSize, scrollback, shell, phone]);
  // Un volet qui reçoit le focus donne le clavier à son terminal.
  // Sur téléphone, le clavier ne s'ouvre qu'au toucher (comme dans Codeman).
  useEffect(() => { if (focus && !readOnly && !phone) termRef.current?.focus(); }, [focus]);
  // Avec le champ de saisie (téléphone), les touches restent repliées derrière
  // le bouton clavier du champ : une seule ligne, seulement sur demande.
  const [keysOpen, setKeysOpen] = useState(phoneControls);
  const showKeys = phone && !readOnly && (typing || (phoneControls && keysOpen));
  const sendKey = d => inputRef.current?.(d);
  return html`<div class=${cls('cm-term', 'cm-term-' + state, over && 'drop-on', showKeys && 'with-keys', fullscreen && 'cli-fullscreen', phoneControls && 'cm-phone-term')}>
    <div class="cm-term-box" ref=${box}></div>
    ${showKeys && html`<${Accessory} send=${sendKey} ctrl=${ctrl} setCtrl=${setCtrl} connected=${state === 'open'} persistent=${phoneControls} dismiss=${typing ? () => termRef.current?.blur() : undefined} />`}
    ${phoneControls && !readOnly && html`<${TerminalLine} id=${sessionId} connected=${state === 'open'} keys=${keysOpen} onKeys=${() => setKeysOpen(v => !v)} onChar=${ch => {
      if (!ctrlRef.current || !sendKey(ctrlByte(ch))) return false;
      setCtrl(false); return true;
    }} />`}
    ${busy ? html`<div class="cm-term-state"><span class="spinner"></span>${t('agents.attach.sending')}</div>`
      : over ? html`<div class="cm-term-state"><${Icon} n="upload" />${t('agents.attach.drop')}</div>`
      : foreign && state === 'open' ? html`<button type="button" class="cm-term-state cm-term-foreign" onClick=${() => reclaimRef.current?.()}><${Icon} n="expand" />${t('agents.term.foreign')}</button>`
      : state !== 'open' && html`<div class="cm-term-state"><i class=${cls('dot', state === 'connecting' || state === 'disconnected' ? 'amber' : '')}></i>${lt('term', state)}</div>`}
  </div>`;
}

function TerminalLine({ id, connected, keys, onKeys, onChar }) {
  const draftKey = agentDraftKey(id);
  const [text, setText] = useState(() => { try { return sessionStorage.getItem(draftKey) || ''; } catch (_) { return ''; } });
  const [busy, setBusy] = useState(false);
  const inflight = useRef(false);
  useEffect(() => { try { text ? sessionStorage.setItem(draftKey, text) : sessionStorage.removeItem(draftKey); } catch (_) {} }, [text]);
  const send = async e => {
    e.preventDefault();
    if (!connected || inflight.current || !text.trim()) return;
    inflight.current = true; setBusy(true);
    try { await sendPrompt(id, text); setText(''); }
    catch (err) { toast(err.code === 'NOT_DELIVERED' ? t('agents.composer.not_delivered') : err.message, 'err'); }
    finally { inflight.current = false; setBusy(false); }
  };
  return html`<form class="composer cm-phone-line" onSubmit=${send}>
    <button type="button" class=${cls('cm-line-keys', keys && 'on')} aria-label=${t('agents.acc.label')} aria-pressed=${String(!!keys)}
      onPointerDown=${e => e.preventDefault()} onClick=${onKeys}><${Icon} n="keyboard" /></button>
    <input type="text" aria-label=${t('mobile.terminal_input')} placeholder=${t('mobile.terminal_input')}
      enterkeyhint="send" autoComplete="off" autoCorrect="off" autoCapitalize="off" spellcheck="false"
      value=${text} onInput=${e => setText(e.target.value)}
      onBeforeInput=${e => { if (e.inputType === 'insertText' && e.data?.length === 1 && onChar(e.data)) e.preventDefault(); }} />
    <button class="send" type="submit" aria-label=${t('agents.composer.send')} disabled=${!connected || busy || !text.trim()}><${Icon} n="arrowUp" /></button>
  </form>`;
}
