import { EditorState, Compartment } from '@codemirror/state';
import {
  EditorView, keymap, lineNumbers, highlightActiveLine, highlightActiveLineGutter,
  drawSelection, rectangularSelection, crosshairCursor, dropCursor, highlightSpecialChars,
} from '@codemirror/view';
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands';
import {
  syntaxHighlighting, HighlightStyle, indentOnInput, bracketMatching,
  foldGutter, foldKeymap, StreamLanguage,
} from '@codemirror/language';
import { closeBrackets, closeBracketsKeymap } from '@codemirror/autocomplete';
import { search, searchKeymap, highlightSelectionMatches, openSearchPanel } from '@codemirror/search';
import { tags as t } from '@lezer/highlight';

import { javascript } from '@codemirror/lang-javascript';
import { go } from '@codemirror/lang-go';
import { python } from '@codemirror/lang-python';
import { rust } from '@codemirror/lang-rust';
import { html } from '@codemirror/lang-html';
import { css } from '@codemirror/lang-css';
import { json } from '@codemirror/lang-json';
import { yaml } from '@codemirror/lang-yaml';
import { sql } from '@codemirror/lang-sql';
import { markdown } from '@codemirror/lang-markdown';
import { cpp } from '@codemirror/lang-cpp';
import { xml } from '@codemirror/lang-xml';
import { shell } from '@codemirror/legacy-modes/mode/shell';
import { dockerFile } from '@codemirror/legacy-modes/mode/dockerfile';
import { toml } from '@codemirror/legacy-modes/mode/toml';
import { properties } from '@codemirror/legacy-modes/mode/properties';
import { diff } from '@codemirror/legacy-modes/mode/diff';
import { nginx } from '@codemirror/legacy-modes/mode/nginx';

const stream = mode => () => StreamLanguage.define(mode);

const BY_NAME = {
  dockerfile: { id: 'dockerfile', label: 'Dockerfile', ext: stream(dockerFile) },
  makefile: { id: 'shell', label: 'Makefile', ext: stream(shell) },
  gnumakefile: { id: 'shell', label: 'Makefile', ext: stream(shell) },
  justfile: { id: 'shell', label: 'Justfile', ext: stream(shell) },
  '.bashrc': { id: 'shell', label: 'Shell', ext: stream(shell) },
  '.zshrc': { id: 'shell', label: 'Shell', ext: stream(shell) },
  '.profile': { id: 'shell', label: 'Shell', ext: stream(shell) },
  '.gitignore': { id: 'properties', label: 'Gitignore', ext: stream(properties) },
  '.dockerignore': { id: 'properties', label: 'Dockerignore', ext: stream(properties) },
  'nginx.conf': { id: 'nginx', label: 'Nginx', ext: stream(nginx) },
  'go.mod': { id: 'go', label: 'Go Mod', ext: () => go() },
  'go.sum': { id: 'text', label: 'Go Sum', ext: () => [] },
};

const BY_EXT = {
  js: { id: 'javascript', label: 'JavaScript', ext: () => javascript() },
  mjs: { id: 'javascript', label: 'JavaScript', ext: () => javascript() },
  cjs: { id: 'javascript', label: 'JavaScript', ext: () => javascript() },
  jsx: { id: 'jsx', label: 'JSX', ext: () => javascript({ jsx: true }) },
  ts: { id: 'typescript', label: 'TypeScript', ext: () => javascript({ typescript: true }) },
  mts: { id: 'typescript', label: 'TypeScript', ext: () => javascript({ typescript: true }) },
  cts: { id: 'typescript', label: 'TypeScript', ext: () => javascript({ typescript: true }) },
  tsx: { id: 'tsx', label: 'TSX', ext: () => javascript({ jsx: true, typescript: true }) },
  go: { id: 'go', label: 'Go', ext: () => go() },
  py: { id: 'python', label: 'Python', ext: () => python() },
  pyw: { id: 'python', label: 'Python', ext: () => python() },
  pyi: { id: 'python', label: 'Python', ext: () => python() },
  rs: { id: 'rust', label: 'Rust', ext: () => rust() },
  html: { id: 'html', label: 'HTML', ext: () => html() },
  htm: { id: 'html', label: 'HTML', ext: () => html() },
  vue: { id: 'html', label: 'Vue', ext: () => html() },
  svelte: { id: 'html', label: 'Svelte', ext: () => html() },
  css: { id: 'css', label: 'CSS', ext: () => css() },
  scss: { id: 'css', label: 'SCSS', ext: () => css() },
  less: { id: 'css', label: 'Less', ext: () => css() },
  json: { id: 'json', label: 'JSON', ext: () => json() },
  jsonc: { id: 'json', label: 'JSON', ext: () => json() },
  jsonl: { id: 'json', label: 'JSONL', ext: () => json() },
  yml: { id: 'yaml', label: 'YAML', ext: () => yaml() },
  yaml: { id: 'yaml', label: 'YAML', ext: () => yaml() },
  sql: { id: 'sql', label: 'SQL', ext: () => sql() },
  md: { id: 'markdown', label: 'Markdown', ext: () => markdown() },
  markdown: { id: 'markdown', label: 'Markdown', ext: () => markdown() },
  c: { id: 'c', label: 'C', ext: () => cpp() },
  h: { id: 'c', label: 'C/C++', ext: () => cpp() },
  cc: { id: 'cpp', label: 'C++', ext: () => cpp() },
  cpp: { id: 'cpp', label: 'C++', ext: () => cpp() },
  cxx: { id: 'cpp', label: 'C++', ext: () => cpp() },
  hpp: { id: 'cpp', label: 'C++', ext: () => cpp() },
  hh: { id: 'cpp', label: 'C++', ext: () => cpp() },
  xml: { id: 'xml', label: 'XML', ext: () => xml() },
  svg: { id: 'xml', label: 'SVG', ext: () => xml() },
  plist: { id: 'xml', label: 'XML', ext: () => xml() },
  sh: { id: 'shell', label: 'Shell', ext: stream(shell) },
  bash: { id: 'shell', label: 'Bash', ext: stream(shell) },
  zsh: { id: 'shell', label: 'Zsh', ext: stream(shell) },
  fish: { id: 'shell', label: 'Fish', ext: stream(shell) },
  env: { id: 'shell', label: 'Env', ext: stream(shell) },
  dockerfile: { id: 'dockerfile', label: 'Dockerfile', ext: stream(dockerFile) },
  toml: { id: 'toml', label: 'TOML', ext: stream(toml) },
  ini: { id: 'ini', label: 'INI', ext: stream(properties) },
  cfg: { id: 'ini', label: 'Config', ext: stream(properties) },
  conf: { id: 'ini', label: 'Config', ext: stream(properties) },
  properties: { id: 'ini', label: 'Properties', ext: stream(properties) },
  service: { id: 'ini', label: 'Systemd', ext: stream(properties) },
  timer: { id: 'ini', label: 'Systemd', ext: stream(properties) },
  socket: { id: 'ini', label: 'Systemd', ext: stream(properties) },
  diff: { id: 'diff', label: 'Diff', ext: stream(diff) },
  patch: { id: 'diff', label: 'Patch', ext: stream(diff) },
  nginx: { id: 'nginx', label: 'Nginx', ext: stream(nginx) },
};

export function detectLanguage(filePath) {
  const base = String(filePath || '').split('/').pop().toLowerCase();
  if (BY_NAME[base]) {
    const spec = BY_NAME[base];
    return { id: spec.id, label: spec.label, extension: spec.ext() };
  }
  if (base.startsWith('dockerfile.')) {
    return { id: 'dockerfile', label: 'Dockerfile', extension: stream(dockerFile)() };
  }
  if (base.startsWith('.env')) {
    return { id: 'shell', label: 'Env', extension: stream(shell)() };
  }
  const dot = base.lastIndexOf('.');
  if (dot > 0) {
    const ext = base.slice(dot + 1);
    if (BY_EXT[ext]) {
      const spec = BY_EXT[ext];
      return { id: spec.id, label: spec.label, extension: spec.ext() };
    }
  }
  return { id: 'text', label: 'Text', extension: [] };
}

export const loomHighlightStyle = HighlightStyle.define([
  { tag: [t.keyword, t.modifier, t.controlKeyword, t.moduleKeyword, t.definitionKeyword], color: 'var(--cm-kw)' },
  { tag: [t.string, t.special(t.string), t.regexp], color: 'var(--cm-str)' },
  { tag: [t.number, t.bool, t.null, t.atom], color: 'var(--cm-num)' },
  { tag: [t.function(t.variableName), t.function(t.propertyName), t.labelName], color: 'var(--cm-fn)' },
  { tag: [t.typeName, t.className, t.namespace, t.macroName], color: 'var(--cm-type)' },
  { tag: [t.propertyName, t.attributeName], color: 'var(--cm-prop)' },
  { tag: [t.variableName, t.definition(t.variableName)], color: 'var(--cm-var)' },
  { tag: [t.comment, t.lineComment, t.blockComment, t.docComment], color: 'var(--cm-comment)', fontStyle: 'italic' },
  { tag: [t.operator, t.punctuation, t.bracket, t.separator], color: 'var(--cm-op)' },
  { tag: [t.tagName, t.angleBracket], color: 'var(--cm-tag)' },
  { tag: [t.meta, t.processingInstruction, t.heading], color: 'var(--cm-meta)', fontWeight: '600' },
  { tag: t.invalid, color: 'var(--cm-err)', textDecoration: 'underline' },
  { tag: t.emphasis, fontStyle: 'italic' },
  { tag: t.strong, fontWeight: '600' },
  { tag: t.strikethrough, textDecoration: 'line-through' },
]);

export function createCodeExtensions({ language, wrapCompartment, onChange, onCursor, onSave }) {
  return [
    lineNumbers(),
    highlightActiveLineGutter(),
    highlightSpecialChars(),
    history(),
    foldGutter(),
    drawSelection(),
    dropCursor(),
    EditorState.allowMultipleSelections.of(true),
    indentOnInput(),
    syntaxHighlighting(loomHighlightStyle, { fallback: true }),
    bracketMatching(),
    closeBrackets(),
    rectangularSelection(),
    crosshairCursor(),
    highlightActiveLine(),
    highlightSelectionMatches(),
    search({ top: true }),
    wrapCompartment.of([]),
    language || [],
    keymap.of([
      {
        key: 'Mod-s',
        preventDefault: true,
        run: () => { if (onSave) onSave(); return true; },
      },
      ...closeBracketsKeymap,
      ...defaultKeymap,
      ...searchKeymap,
      ...historyKeymap,
      ...foldKeymap,
      indentWithTab,
    ]),
    EditorView.updateListener.of(update => {
      if (update.docChanged && onChange) onChange(update.state.doc.toString());
      if ((update.selectionSet || update.docChanged) && onCursor) {
        const head = update.state.selection.main.head;
        const line = update.state.doc.lineAt(head);
        onCursor({ line: line.number, col: head - line.from + 1, lines: update.state.doc.lines });
      }
    }),
  ];
}

export { EditorState, EditorView, Compartment, openSearchPanel };
