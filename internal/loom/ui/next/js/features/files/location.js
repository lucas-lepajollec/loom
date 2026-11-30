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
