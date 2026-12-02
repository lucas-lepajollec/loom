import { html, useEffect, useMemo, useRef, useState, useStore } from '../../core/lib.js';
import { upload } from '../conversation/upload.js';
import { defaultLocalCLI, nativeSessions, refreshNative, nativeRoute as routeKey, nativeBase as baseFor } from './native-store.js';
import { get, post, request } from '../../core/api.js';
import { go } from '../../core/state.js';
import { t } from '../../core/i18n.js';
import { FolderPicker } from '../../ui/folder.js';
import { confirm } from '../../ui/dialog.js';
import { openTerminalWith, TermView } from '../terminals/page.js';
import { SpawnSubagentForm } from './inspector.js';
import { ConversationItem } from './native-conversation.js';
import { conversationRows, localCommands, slashMatches } from './native-events.js';

const localBase=baseFor('local');
const uuid = () => {
  const b = crypto.getRandomValues(new Uint8Array(16));
  b[6] = (b[6] & 15) | 64; b[8] = (b[8] & 63) | 128;
  const h = Array.from(b, x => x.toString(16).padStart(2, '0')).join('');
  return [h.slice(0,8), h.slice(8,12), h.slice(12,16), h.slice(16,20), h.slice(20)].join('-');
};

export function NativeAgents({ id: path = '', onNavigate, initialDir = '', initialProvider = '' }) {
  const marker=path.lastIndexOf('~'), target=marker<0?'local':path.slice(0,marker), id=marker<0?path:path.slice(marker+1);
  const base=baseFor(target);
  const observed=useStore(nativeSessions,state=>id && state.rows.find(row=>row.id===path));
  const [targets,setTargets]=useState([]);
  const [inventory, setInventory] = useState(null), [error, setError] = useState('');
  const [provider, setProvider] = useState(''), [dir, setDir] = useState('');
  const [switching, setSwitching] = useState(false);
  const [browse, setBrowse] = useState(false), [busy, setBusy] = useState(false);
  const retry = useRef(null), transcriptInput=useRef(null);
  const [imported,setImported]=useState(null);
  async function importTranscript(file){
    if(!file || busy)return;
    setBusy(true);setError('');setImported(null);
    try{
      const response=await request(localBase+'/transcript',{method:'POST',headers:{'Content-Type':'application/x-ndjson'},body:file,timeout:120000});
      const result=await response.json();
      if(!response.ok)throw Error(result.error);
      setImported(result);
      const data=await get(base);
      setInventory(data);
      refreshNative().catch(()=>{});
    }catch(e){setError(e.message);}finally{setBusy(false);if(transcriptInput.current)transcriptInput.current.value='';}
  }
  useEffect(() => {
    let active = true;
    setError('');setImported(null);setInventory(null);setBrowse(false);setSwitching(false);retry.current=null;
    if(target!=='local')get(localBase).then(r=>{if(active)setTargets(r.targets||[]);}).catch(()=>{});
    get(base).then(r => {
      if (!active) return;
      const profiles = Array.isArray(r?.profiles) ? r.profiles : [];
      const sessions = Array.isArray(r?.sessions) ? r.sessions : [];
      const targetsList = Array.isArray(r?.targets) ? r.targets : [];
      setInventory({ ...(r && typeof r === 'object' ? r : {}), profiles, sessions, targets: targetsList });
      setDir(initialDir || r?.defaultDir || '');
      if (target === 'local') setTargets(targetsList);
      setProvider(profiles.find(p => p.available && p.id === (initialProvider || (target === 'local' && defaultLocalCLI())))?.id || profiles.find(p => p.available && p.conversation)?.id || 'shell');
    }).catch(e => { if (active) setError(e.message); });
    return () => { active = false; };
  }, [id,target,initialDir,initialProvider]);
  async function create(e) {
    e.preventDefault(); if (busy || switching || !inventory) return;
    setBusy(true); setError('');
    const signature = JSON.stringify([provider, dir]);
    if (retry.current?.signature !== signature) retry.current = {signature, id: uuid()};
    try {
      const r = await post(base, { id: retry.current.id, provider, dir }, {waitForApproval:true});
      if (!r.ok) throw Error(r.error);
      retry.current = null; refreshNative().catch(()=>{}); go('agents','native',routeKey(target,r.session.id)); onNavigate?.();
    } catch (e) { setError(e.message); } finally { setBusy(false); }
  }
  if (id) return html`<${NativeThread} key=${path} id=${id} target=${target} session=${observed || inventory?.sessions.find(x=>x.id===id)} />`;
  return html`<section class="cm-scroll native-agents"><h2>${t('native.title')}</h2>
    ${target==='local' && html`<div class="native-controls"><input type="file" hidden ref=${transcriptInput} accept=".jsonl,.ndjson" onChange=${e=>importTranscript(e.target.files[0])} /><button class="btn" disabled=${busy} onClick=${()=>transcriptInput.current.click()}>${t('native.import_jsonl')}</button></div>`}
    ${imported && html`<p role="status">${t('native.import_result',{events:imported.events,unsupported:imported.unsupported})} <a onClick=${onNavigate} href=${'#/agents/native/'+imported.session.id}>${t('native.open')}</a></p>`}
    ${targets.length>0 && html`<label class="field">${t('native.machine')}<select class="input" value=${target} onChange=${e=>{setSwitching(true);go('agents','native',routeKey(e.target.value));onNavigate?.();}}>
      <option value="local">${t('native.local')}</option>${targets.map(m=>html`<option value=${m.id}>${m.name || m.id}</option>`)}</select></label>`}
    ${error && html`<p role="alert" class="note err">${error}</p>`}
    ${inventory && !switching && html`<form data-machine=${target} onSubmit=${create} class="native-controls">
      <label>${t('native.cli')}<select class="input" value=${provider} onChange=${e=>setProvider(e.target.value)}>
        ${inventory.profiles.map(p=>html`<option value=${p.id} disabled=${!p.available}>${p.id}</option>`)}</select></label>
      <label>${t('agents.new.folder')}<input class="input" required value=${dir} onInput=${e=>setDir(e.target.value)} /></label>
      <button class="btn" type="button" onClick=${()=>setBrowse(true)}>${t('native.browse')}</button>
      <button class="btn primary" disabled=${busy || !inventory.available}>${t('native.create')}</button></form>
      ${!inventory.available && html`<p role="status">${t('native.no_tmux')}</p>`}
      <div class="native-list">${inventory.sessions.map(s=>html`<a class="item" onClick=${onNavigate} href=${'#/agents/native/'+encodeURIComponent(routeKey(target,s.id))}><strong>${s.name || s.provider}</strong><span>${s.dir}</span><small>${new Date(s.created).toLocaleString()}</small></a>`)}</div>`}
    ${browse && html`<${FolderPicker} listFolders=${target==='local'?undefined:path=>get('/api/machines/folders?'+new URLSearchParams({machine:target,path}))} start=${dir} onClose=${()=>setBrowse(false)} onPick=${p=>{setDir(p);setBrowse(false);}} />`}</section>`;
}

export function NativeThread({id,session,target}) {
  const [terminal,setTerminal]=useState(null);
  const [childProfiles,setChildProfiles]=useState(null);
  async function showChildForm(){
    try{
      const data=await get(localBase);
      setChildProfiles(data.profiles.filter(p=>p.available && p.conversation).map(p=>({id:p.id,label:p.id})));
    } catch(e){setError(e.message);}
  }
  const [events,setEvents]=useState([]), [live,setLive]=useState(false), [error,setError]=useState('');
  const [draft,setDraft]=useState(''), [busy,setBusy]=useState(false), [menu,setMenu]=useState('');
  const [files,setFiles]=useState([]);const picker=useRef(null);
  const sendRetry=useRef(null), end=useRef(null), follow=useRef(true);
  const endpoint=baseFor(target)+'/'+encodeURIComponent(id);
  useEffect(()=>{
    let active=true, cursor=0, timer;
    const controller=new AbortController();
    async function read() {
      let delay=850;
      try {
        const page=await get(endpoint+'?cursor='+cursor,{signal:controller.signal});
        if (!active) return;
        setLive(page.live); cursor=page.cursor;
        if(page.events.length) setEvents(prev=>prev.concat(page.events));
        if(page.more) delay=0;
      } catch(e){if(active) setError(e.message);delay=2500;}
      if(active) timer=setTimeout(read,delay);
    }
    read(); return ()=>{active=false;controller.abort();clearTimeout(timer);};
  },[endpoint]);
  useEffect(()=>{if(follow.current)end.current?.scrollIntoView({block:'nearest'});},[events]);
  const {rows,pending}=useMemo(()=>conversationRows(events),[events]);
  const status=live ? events.findLast(e=>e.kind==='state')?.key || 'starting' : 'stopped';
  const models=events.findLast(e=>e.kind==='models')?.options || [];
  const model=events.findLast(e=>e.kind==='model')?.text || '';
  async function act(kind,text='',key='',values) {
    if(busy)return;setBusy(true);setError('');
    try {
      let attachment;
      if(kind==='terminal'){
        const spec=await get(endpoint+'?attach=1');
        const list=await get('/api/terminals');
        attachment=list.terminals?.find(t=>t.running && t.target===target && t.command===spec.command);
        if(!attachment) attachment=await openTerminalWith({target,dir:spec.dir,command:spec.command,title:session?.provider},undefined,false);
        if(!attachment)return false;
      }
      const paths=kind==='send'?files.map(f=>f.path):undefined;
      const signature=JSON.stringify([kind,text,key,values,paths]);
      if(sendRetry.current?.signature!==signature)sendRetry.current={signature,id:uuid()};
      const r=await post(endpoint,{id:sendRetry.current.id,kind,text,key,values,files:paths});
      if(!r.ok)throw Error(r.error);
      sendRetry.current=null;refreshNative().catch(()=>{});
      if(kind==='send'){setDraft('');setFiles([]);}
      if(kind==='terminal')setTerminal(attachment);
      return true;
    } catch(e){setError(e.message);return false;} finally{setBusy(false);}
  }
  async function attach(list){
    if(busy)return;setBusy(true);
    try{for(const file of [...list].slice(0,16-files.length)){const item=await upload(file);setFiles(prev=>[...prev,item]);}}
    catch(e){setError(e.message);}finally{setBusy(false);if(picker.current)picker.current.value='';}
  }
  const providerCommands = events.findLast(e=>e.kind==='commands')?.options || [];
  const local = localCommands.filter(c=>c==='/model'?models.length:c==='/effort'||c==='/permissions'?events.some(e=>e.kind==='setting'&&e.key===c.slice(1)):true);
  const external = providerCommands.filter(o=>!localCommands.includes(o.id));
  const commands = [...local, ...external.map(o=>o.id)];
  function command(cmd) {
    if (external.some(o=>o.id===cmd)) {
      setMenu('');setDraft(cmd+' ');composer.current?.focus();return;
    }
    setDraft('');
    if(cmd==='/terminal')return act('terminal');
    if(cmd==='/stop')return act('interrupt');
    setMenu(cmd);
  }
  function submit(e){
    e?.preventDefault();
    if(draft.startsWith('/')){
      if(local.includes(draft.trim())){command(draft.trim());return;}
      if(!external.some(o=>o.id===draft.trim().split(/\s+/,1)[0])){setMenu('/help');return;}
    }
    if(draft.trim() && status==='ready')act('send',draft);
  }
  const setting=events.findLast(e=>e.kind==='setting'&&e.key===menu.slice(1));
  const composer = useRef(null);
  const visible=rows.filter(e=>!['identity','models','state','model','setting','commands'].includes(e.kind));
  return html`<section class="native-thread">
    <header class="native-controls"><a class="btn" href=${'#/agents/native/'+encodeURIComponent(routeKey(target))}>${t('native.title')}</a><b>${session?.name || session?.provider}</b>
      <small role="status">${t(`native.${status}`)} ${model}</small>
      <button class="btn" disabled=${busy || !live || status==='working'} onClick=${()=>terminal?setTerminal(null):act('terminal')}>${terminal?t('agents.view.chat'):t('native.terminal')}</button>
      <button class="btn" disabled=${busy || !live} onClick=${async()=>{if(await confirm(t('native.close'), '', {danger:true}))act('close');}}>${t('native.close')}</button>
      ${live && target==='local' && html`<button class="btn" onClick=${showChildForm}>${t('agents.orch.new_subagent')}</button>`}</header>
    ${terminal && html`<${TermView} t=${terminal} machineName=${target} phone=${innerWidth<=760} onExit=${()=>setTerminal(null)} />`}
    ${childProfiles && html`<${SpawnSubagentForm} session=${{id,mode:session?.provider}} nativeProfiles=${childProfiles} onCancel=${()=>setChildProfiles(null)} onSpawned=${()=>{setChildProfiles(null);refreshNative().catch(()=>{});}} />`}
    <div class="native-log" hidden=${!!terminal} onScroll=${e=>{const el=e.currentTarget;follow.current=el.scrollHeight-el.scrollTop-el.clientHeight<80;}}>
    ${visible.map((row,i)=>html`<${ConversationItem} key=${i} item=${row} active=${live&&pending.has(row.key)} busy=${busy} answer=${(key,value,values)=>act('answer',value,key,values)} />`)}
    <div ref=${end}></div></div>
    ${error && html`<p role="alert" class="note err">${error}</p>`}
    ${(menu==='/help' || draft.startsWith('/')) && html`<div class="native-controls">${(menu==='/help'?commands:slashMatches(draft,commands)).map(cmd=>html`<button class="btn" title=${external.find(o=>o.id===cmd)?.label} onClick=${()=>command(cmd)}>${cmd}</button>`)}</div>`}
    ${!live && events.some(e=>e.kind==='identity') && html`<button class="btn" disabled=${busy} onClick=${()=>act('resume')}>${t('native.resume')}</button>`}
    ${setting && menu!=='/model' && html`<label>${t(`native.${setting.key}`)}<select class="input" value=${setting.text} disabled=${busy||status!=='ready'} onChange=${async e=>{if(await act(setting.key,e.target.value))setMenu('');}}>
      ${setting.options.map(o=>html`<option value=${o.id}>${o.label}</option>`)}</select></label>`}
    ${menu==='/model' && html`<label>${t('native.model')}<select class="input" aria-label=${t('native.model')} disabled=${busy||status!=='ready'||!models.length} onChange=${async e=>{if(await act('model',e.target.value))setMenu('');}}>
      <option value="">${model || t('native.model')}</option>${models.map(o=>html`<option value=${o.id}>${o.label}</option>`)}</select></label>`}
    ${files.length>0 && html`<div class="native-controls">${files.map(f=>html`<button class="btn" title=${t('native.remove_file')} onClick=${()=>setFiles(prev=>prev.filter(x=>x!==f))}>${f.name} ×</button>`)}</div>`}
    <form class="native-controls" onSubmit=${submit}><input type="file" multiple hidden ref=${picker} onChange=${e=>attach(e.target.files)} /><button class="btn" type="button" disabled=${busy||!live||target!=='local'} aria-label=${t('native.attach')} onClick=${()=>picker.current.click()}>+</button><button class="btn" type="button" aria-label=${t('native.commands')} onClick=${()=>setMenu(menu?'':'/help')}>/</button>
    <textarea class="input grow" ref=${composer} aria-label=${t('native.prompt')} placeholder=${t('native.prompt')} value=${draft} onInput=${e=>{setDraft(e.target.value);setMenu('');}}
      onKeyDown=${e=>{if(e.key==='Enter'&&!e.shiftKey&&!e.isComposing)submit(e);}}></textarea>
    ${status==='working'?html`<button class="btn" type="button" disabled=${busy} onClick=${()=>act('interrupt')}>${t('native.stop')}</button>`
    :html`<button class="btn primary" disabled=${busy || !draft.trim() || (status!=='ready' && !draft.startsWith('/'))}>${t('native.send')}</button>`}</form></section>`;
}
