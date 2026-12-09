import { createContext, useContext } from '../../core/lib.js';

export const FileLocation = createContext({ scope: 'brain', machine: '' });
export const useFileLocation = () => useContext(FileLocation);
export const machineFilesRoute = machine => 'm:' + machine;

export function fileQuery({ scope, machine }, separator = '?') {
  const params = new URLSearchParams();
  if (scope === 'machine') params.set('scope', 'machine');
  if (machine) params.set('machine', machine);
  const query = params.toString();
  return query ? separator + query : '';
}

const SESSION_KEY = 'loom.files.session';
const machineKey = id => 'loom.files.machine.' + (id || 'local');

const readStore = (k, fallback) => {
  try { const v = JSON.parse(localStorage.getItem(k)); return v ?? fallback; } catch (_) { return fallback; }
};
const writeStore = (k, v) => {
  try { localStorage.setItem(k, JSON.stringify(v)); } catch (_) {}
};

// Mémoire en RAM pour réafficher instantanément l'arborescence quand on revient sur Fichiers.
export const filesCache = {
  lists: new Map(),
  brain: null,
  machines: null,
  brainMachine: '',
  searchQ: '',
};

export const listCacheKey = (machine, path) => (machine || 'local') + ':' + (path || '.');

export const loadSession = () => readStore(SESSION_KEY, null);
export const saveSession = next => writeStore(SESSION_KEY, next);

export function loadMachineState(machine) {
  const s = readStore(machineKey(machine), null);
  return {
    dir: typeof s?.dir === 'string' ? s.dir : '',
    open: Array.isArray(s?.open) ? s.open : [],
    file: typeof s?.file === 'string' ? s.file : '',
  };
}

export function saveMachineState(machine, patch) {
  const prev = loadMachineState(machine);
  const next = { ...prev, ...patch };
  if (Array.isArray(next.open) && next.open.length > 200) next.open = next.open.slice(-200);
  writeStore(machineKey(machine), next);
  return next;
}
