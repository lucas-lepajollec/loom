// Éditeur de code IDE léger : CodeMirror 6 (vendor/code-editor, chargé à la
// demande), adaptatif au langage du fichier, numéros de ligne, repliage,
// recherche/remplacement (Ctrl+F), retour à la ligne et sauvegarde (Ctrl+S).
import { t } from '../../core/i18n.js';
import { html, useState, useEffect, useRef, cls } from '../../core/lib.js';
import { Icon } from '../../ui/icons.js';

let codeLib = null;
const loadCodeLib = () => (codeLib = codeLib || import('/next/vendor/code-editor/code-editor.mjs'));
const WRAP_KEY = 'loom.files.code.wrap';
const loadWrap = () => { try { return JSON.parse(localStorage.getItem(WRAP_KEY)) === true; } catch (_) { return false; } };
const saveWrap = v => { try { localStorage.setItem(WRAP_KEY, JSON.stringify(!!v)); } catch (_) {} };

export function CodeEditor({ path, content, conflictBar, onChange, onSave }) {
  const host = useRef(null);
  const viewRef = useRef(null);
  const wrapComp = useRef(null);
  const libRef = useRef(null);
  const onChangeRef = useRef(onChange);
  const onSaveRef = useRef(onSave);
  onChangeRef.current = onChange;
  onSaveRef.current = onSave;

  const [lang, setLang] = useState('');
  const [wrap, setWrap] = useState(loadWrap);
  const [cursor, setCursor] = useState(() => ({
    line: 1,
    col: 1,
    lines: Math.max(1, String(content || '').split('\n').length),
  }));
  const [failed, setFailed] = useState('');

  useEffect(() => {
    let alive = true;
    let view = null;
    loadCodeLib().then(m => {
      if (!alive || !host.current) return;
      libRef.current = m;
      const detected = m.detectLanguage(path);
      setLang(detected.label);
      const compartment = new m.Compartment();
      wrapComp.current = compartment;
      const extensions = m.createCodeExtensions({
        language: detected.extension,
        wrapCompartment: compartment,
        onChange: v => onChangeRef.current?.(v),
        onCursor: pos => setCursor(pos),
        onSave: () => onSaveRef.current?.(),
      });
      const state = m.EditorState.create({ doc: content || '', extensions });
      view = new m.EditorView({ state, parent: host.current });
      viewRef.current = view;
      if (wrap) {
        view.dispatch({ effects: compartment.reconfigure(m.EditorView.lineWrapping) });
      }
    }).catch(e => {
      if (alive) setFailed(e.message || String(e));
    });
    return () => {
      alive = false;
      if (view) view.destroy();
      viewRef.current = null;
    };
  }, [path]);

  useEffect(() => {
    const view = viewRef.current;
    const comp = wrapComp.current;
    const m = libRef.current;
    if (!view || !comp || !m) return;
    view.dispatch({ effects: comp.reconfigure(wrap ? m.EditorView.lineWrapping : []) });
  }, [wrap]);

  const toggleWrap = () => setWrap(w => { const next = !w; saveWrap(next); return next; });
  const openFind = () => {
    const view = viewRef.current;
    const m = libRef.current;
    if (view && m) { view.focus(); m.openSearchPanel(view); }
  };

  if (failed) {
    return html`<div class="fl-body fl-raw">${conflictBar}
      <textarea class="fl-raw-in mono" spellcheck="false" aria-label=${path} defaultValue=${content} onInput=${e => onChange(e.target.value)}></textarea></div>`;
  }

  return html`<div class="fl-code-wrap">
    ${conflictBar}
    <div class="fl-code-host" ref=${host} aria-label=${path}></div>
    <footer class="fl-code-bar">
      ${lang && html`<span class="fl-code-lang mono">${lang}</span>`}
      <span class="fl-code-meta mono">${t('files.code_pos', { line: cursor.line, col: cursor.col })} · ${t('files.code_lines', { count: cursor.lines })}</span>
      <span class="grow"></span>
      <button type="button" class="fl-code-btn" title=${t('files.code_find')} onClick=${openFind}><${Icon} n="search" /><span>${t('files.code_find')}</span></button>
      <button type="button" class=${cls('fl-code-btn', wrap && 'on')} aria-pressed=${String(wrap)} title=${t('files.code_wrap')} onClick=${toggleWrap}><span>${t('files.code_wrap')}</span></button>
      <button type="button" class="fl-code-btn" title=${t('files.code_save')} onClick=${() => onSave?.()}><span>${t('files.code_save')}</span></button>
    </footer>
  </div>`;
}
