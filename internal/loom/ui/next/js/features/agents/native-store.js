import { get } from '../../core/api.js';
import { createStore, useEffect } from '../../core/lib.js';
import { singleFlight, visibleRefresh } from '../../core/poll.js';
import { toast } from '../../ui/dialog.js';
import { t } from '../../core/i18n.js';

const defaultCLIKey = 'loom.native.localCLI';
export function defaultLocalCLI() {
  try { return localStorage.getItem(defaultCLIKey) || ''; } catch { return ''; }
}
export function saveDefaultLocalCLI(id) {
  if (id) localStorage.setItem(defaultCLIKey, id);
  else localStorage.removeItem(defaultCLIKey);
}

export const nativeSessions = createStore({ rows: [], loaded: false });
export function nativeSessionRow(row) {
  return {...row, native:true, mode:row.provider, workingDir:row.dir,
    status:row.state, createdAt:row.created, lastActivityAt:row.updated || row.created};
}
export const nativeRoute = (target,id='') => target==='local'?id:target+'~'+id;
export const nativeBase = target => target==='local'?'/api/agents/native':'/api/machines/'+encodeURIComponent(target)+'/agents/native';
const retryAt=new Map();
export const refreshNative = singleFlight(async () => {
  const page = await get(nativeBase('local'));
  const previous = nativeSessions.get();
  const targets=page.targets || [];
  const remote=await Promise.all(targets.map(async ({id})=>{
    const offline = () => previous.rows.filter(row=>row.target===id).map(row=>({...row,offline:true}));
    if((retryAt.get(id) || 0)>Date.now())return offline();
    try {
      const inventory=await get(nativeBase(id),{timeout:3500});
      retryAt.delete(id);
      return inventory.sessions.map(row=>({...row,sessionId:row.id,id:nativeRoute(id,row.id),target:id}));
    } catch {
      retryAt.set(id,Date.now()+30000);
      return offline();
    }
  }));
  const rows=[...page.sessions,...remote.flat()];
  const before=new Map(previous.rows.map(s=>[s.id,s]));
  for (const row of rows) {
    const old = before.get(row.id);
    const relevant = previous.loaded && (row.pending > (old?.pending || 0) || row.noticeAt > (old?.noticeAt || 0));
    if (relevant) toast(row.provider + ' · ' + (row.pending ? t('native.request') : row.notice), 'info',
      {label:t('native.open'),run:()=>{ location.hash='#/agents/native/'+encodeURIComponent(row.id); }});
  }
  nativeSessions.set({rows,loaded:true});
});
export function useNativePresence(){
  useEffect(()=>visibleRefresh(refreshNative,5000),[]);
}
