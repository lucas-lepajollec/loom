import { get, post } from '../../core/api.js';
import { singleFlight } from '../../core/poll.js';

const url='/api/agents/schedule';
const snapshot=singleFlight(()=>get(url));
async function change(op,id,patch={}) {
  const r=await post(url,{op,id,...patch});
  if(!r.ok) throw Error(r.error);
  return r;
}
export const nativeSchedule={
  cronJobs:async()=>(await snapshot()).jobs,
  cronRuns:async()=>(await snapshot()).runs,
  cronJobRuns:async id=>(await snapshot()).runs.filter(r=>r.cronJobId===id),
  cronCreate:job=>change('create','',{job:{...job,timezone:Intl.DateTimeFormat().resolvedOptions().timeZone}}),
  cronUpdate:(id,job)=>change('update',id,{job}),
  cronDelete:id=>change('delete',id),
  cronEnable:(id,enabled)=>change('enable',id,{enabled}),
  cronImport:id=>change('import',id),
  cronRun:id=>change('run',id),
};
