// Run with the ui-routes Playwright dependencies installed and a built Loom binary.
// The mock CLI has no network operations. The supplied HOME contains no logins.
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, mkdir, readFile, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import net from 'node:net';
import { chromium } from 'playwright';

const binary = resolve(process.argv[2] || 'bin/loom');
const root = await mkdtemp(join(tmpdir(), 'loom-native-browser-'));
const bin = join(root, 'bin'), home = join(root, 'home');
await mkdir(bin); await mkdir(home);
await writeFile(join(bin, 'claude'), `#!/usr/bin/env python3
import sys,json
if "--version" in sys.argv:
 print("2.1.333");sys.exit()
if "-p" not in sys.argv:
 print("Loom terminal fixture ready",flush=True); input(); sys.exit(0)
def emit(**row): print(json.dumps(row),flush=True)
for line in sys.stdin:
 m=json.loads(line)
 if m["type"]=="control_request":
  emit(type="control_response",response={"request_id":m["request_id"],"subtype":"success","response":{"commands":[{"name":"review","description":"Review a change"}],"models":[{"value":"demo","displayName":"Demo"}]}})
 elif m["type"]=="user":
  emit(type="system",subtype="init",session_id=m["session_id"])
  emit(type="control_request",request_id="synthetic",request={"subtype":"can_use_tool","tool_name":"Read","input":{"file_path":"sample.md"}})
 elif m["type"]=="control_response":
  emit(type="assistant",message={"content":[{"type":"text","text":"**Recovered** in the same conversation."}]})
  emit(type="result",subtype="success")
`, {mode:0o700});
const freePort = () => new Promise((ok,reject)=>{const s=net.createServer().on('error',reject).listen(0,'127.0.0.1',()=>{const p=s.address().port;s.close(()=>ok(p));});});
const port = await freePort();
const base='http://127.0.0.1:'+port;
const env={HOME:home,PATH:bin+':'+process.env.PATH,LOOM_HOME:join(root,'state'),LOOM_WEB_HOST:'127.0.0.1'};
let server,browser,id;
async function boot(){
  server=spawn(binary,['web',String(port)],{env,cwd:root,stdio:'ignore'});
  for(let i=0;i<80;i++){
    try { if((await fetch(base+'/api/ping')).ok)return; } catch {}
    await new Promise(r=>setTimeout(r,100));
  }
  throw Error('isolated Loom server failed to start');
}
async function stop(){
  if(!server||server.exitCode!==null||server.signalCode)return;
  const exited=once(server,'exit');server.kill('SIGTERM');await exited;
}
const post=(url,body)=>fetch(base+url,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
// Use only the scoped credential issued for this fixture's parent worker.
async function scopedClient(parent){
  const bridge=JSON.parse(await readFile(join(env.LOOM_HOME,'mcp-sessions',parent+'.json'),'utf8'));
  const headers={'content-type':'application/json',accept:'application/json, text/event-stream',authorization:'Bearer '+bridge.token};
  let seq=0;
  async function rpc(method,params,notify=false){
    const body={jsonrpc:'2.0',method,params};
    if(!notify)body.id=++seq;
    const r=await fetch(base+'/mcp/loom',{method:'POST',headers,body:JSON.stringify(body),signal:AbortSignal.timeout(30000)});
    assert.ok(r.ok,'MCP '+method+' HTTP '+r.status);
    if(r.headers.has('mcp-session-id'))headers['mcp-session-id']=r.headers.get('mcp-session-id');
    if(notify)return;
    const text=await r.text();
    const event=text.split('\n').find(line=>line.startsWith('data:'));
    const message=JSON.parse(event?event.slice(5):text);
    if(message.error)throw Error(method+' '+message.error.message);
    return message.result;
  }
  await rpc('initialize',{protocolVersion:'2025-03-26',capabilities:{},clientInfo:{name:'loom-fixture',version:'1'}});
  await rpc('notifications/initialized',{},true);
  return async(name,args)=>{
    const result=await rpc('tools/call',{name,arguments:args});
    assert.ok(!result.isError,name+': '+(result.content?.[0]?.text||'').slice(0,200));
    return result.structuredContent || JSON.parse(result.content[0].text);
  };
}
async function checkPairedNode(page) {
  const listen = '127.0.0.1:' + await freePort();
  const address = 'http://' + listen;
  const nodeHome = join(root, 'node-home');
  const nodeDir = join(root, 'node-project');
  await mkdir(nodeHome); await mkdir(nodeDir);
  const options = {cwd:root,env:{HOME:nodeHome,PATH:env.PATH}};
  const args = ['--home',join(root,'node-state'),'--listen',listen];
  execFileSync(binary,['node','init',...args],{...options,stdio:'ignore'});
  const pairing = JSON.parse(execFileSync(binary,['node','pair',...args,'--json'],options));
  const node = spawn(binary,['node','serve',...args],{...options,stdio:'ignore'});
  let route;
  try {
    let ready=false;
    for(let i=0;i<80;i++){
      try {
        const response=await fetch(address+'/api/node/agents/native');
        if([401,403].includes(response.status)){ready=true;break;}
      } catch {}
      await new Promise(r=>setTimeout(r,100));
    }
    assert.ok(ready,'node authenticated listener');
    const paired=await (await post('/api/machines/pair',{address,code:pairing.code})).json();
    assert.ok(paired.ok,'pair disposable node: '+(paired.error || ''));
    const machine=paired.machine.id;
    await page.goto(base+'/#/agents/new');
    await page.locator('.cm-studio-dock .cm-dock-pill').filter({hasText:'This machine'}).click();
    await page.locator('.cm-dock-pop .item').filter({hasText:paired.machine.name || machine}).click();
    await page.locator('.cm-studio[data-machine="'+machine+'"]').waitFor();
    await page.locator('.cm-studio-dock .cm-dock-pill').nth(1).click();
    await page.locator('.cm-dock-pop input').fill(nodeDir);
    await page.keyboard.press('Enter');
    await page.locator('.cm-studio-dock .cm-dock-pill').nth(2).click();
    await page.locator('.cm-dock-pop .item').filter({hasText:'Claude Code'}).click();
    await page.locator('.cm-studio button.send').click();
    await page.waitForURL(url=>decodeURIComponent(url.hash).includes(machine+'~') && /[a-f0-9]{12}$/.test(url.hash));
    const sessionId=decodeURIComponent(page.url()).split('~').pop();
    route='/api/machines/'+machine+'/agents/native/'+sessionId;
    try {
      await page.getByRole('status').filter({hasText:'Ready'}).waitFor({timeout:15000});
    } catch (error) {
      const probe = await (await fetch(base+route)).json();
      const states = (probe.events || []).map(e=>[e.kind,e.key,e.kind==='error'?e.text:undefined]);
      throw Error('node thread '+JSON.stringify({error:probe.error,states,live:probe.live,ui:await page.locator('.native-thread [role=alert]').allTextContents()}),{cause:error});
    }
    await page.getByRole('textbox',{name:'Message',exact:true}).fill('Remote fixture');
    await page.getByRole('button',{name:'Send',exact:true}).click();
    await page.getByRole('button',{name:'Deny',exact:true}).click();
    await page.getByText('Recovered',{exact:true}).waitFor();
    const updates=await Promise.all([post(route,{kind:'pin'}),post(route,{kind:'rename',text:'Paired test'})]);
    assert.ok(updates.every(update=>update.ok));
    const inventory=await (await fetch(base+'/api/machines/'+machine+'/agents/native')).json();
    assert.ok(inventory.sessions.some(s=>s.id===sessionId && s.pinned && s.name==='Paired test'));
    assert.equal((await fetch(base+'/api/agents/native/'+sessionId)).status,404);
    assert.ok(JSON.parse(await readFile(join(root,'node-state','agent-sessions',sessionId,'session.json'))).dir===nodeDir);
    console.log('PASS paired Loom node, remote directory, isolated worker, browser send and refusal');
  } finally {
    if(route) await post(route,{id:crypto.randomUUID(),kind:'close'}).catch(()=>{});
    if(node.exitCode===null && !node.signalCode){
      const ended=once(node,'exit');node.kill('SIGTERM');await ended;
    }
  }
}
try {
  await boot();
  await post('/api/prefs',{onboarded:'1',lang:'en'});
  browser=await chromium.launch();
  const page=await browser.newPage({viewport:{width:1280,height:800}});
  const errors=[];page.on('pageerror',e=>errors.push(e.message));
  await page.goto(base+'/#/agents/settings');
  await page.getByRole('button',{name:'Default local CLI',exact:true}).click();
  await page.getByRole('option',{name:'Shell',exact:true}).click();
  await page.getByRole('link',{name:'Start session',exact:true}).click();
  await page.locator('.cm-studio-dock').getByText('Shell',{exact:true}).waitFor();
  await page.goto(base+'/#/agents/new');
  await page.locator('.cm-studio-dock .cm-dock-pill').last().click();
  await page.locator('.cm-dock-pop .item').filter({hasText:'Claude Code'}).click();
  await page.locator('.cm-studio button.send').click();
  await page.waitForURL(/agents\/native\/[a-f0-9-]+/);id=page.url().split('/').pop();
  await page.getByRole('status').filter({hasText:'Ready'}).waitFor();
  await page.getByRole('textbox',{name:'Message',exact:true}).fill('/mo');
  await page.getByRole('button',{name:'/model',exact:true}).click();
  await page.getByRole('combobox',{name:'Model',exact:true}).selectOption('demo');
  const prompt=page.getByRole('textbox',{name:'Message',exact:true});
  await prompt.fill('/rev');
  await page.getByRole('button',{name:'/review',exact:true}).click();
  assert.equal(await prompt.inputValue(),'/review ');
  await prompt.fill('two lines\nkeep both');await page.getByRole('button',{name:'Send',exact:true}).click();
  await page.getByRole('button',{name:'Deny',exact:true}).waitFor();
  await stop();await boot();
  await page.setViewportSize({width:390,height:844});await page.reload();
  await page.getByRole('button',{name:'Deny',exact:true}).click();
  await page.getByText('Recovered',{exact:true}).waitFor();
  assert.equal(await page.locator('.native-row[data-kind=user]').count(),1);
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
  await page.setViewportSize({width:1280,height:800});
  await page.goto(base+'/#/agents/grid');
  await page.getByText('Recovered',{exact:true}).waitFor();
  await page.locator('.native-thread header button').filter({hasText:/terminal/i}).click();
  await page.locator('.native-thread .xterm').waitFor();
  assert.match(page.url(), /agents\/grid$/);
  await page.locator('.native-thread header [role="status"]').filter({hasText:'Terminal'}).waitFor();
  await page.locator('.native-thread .term-state').waitFor({state:'hidden'});
  await page.locator('.native-thread .xterm-helper-textarea').focus();
  await page.keyboard.press('Enter');
  await page.locator('.native-thread header [role="status"]').filter({hasText:'Ready'}).waitFor();
  const job=await (await post('/api/agents/schedule',{op:'create',job:{
    name:'Shell timer',agentType:'shell',workingDir:root,scheduleType:'once',runAt:Date.now()+1000,
    promptMode:'inline_text',promptText:'echo once >> schedule-proof',concurrencyPolicy:'skip_if_same_agent_running'
  }})).json();
  assert.equal(job.ok,true,job.error);
  let run;
  for(let i=0;i<120;i++){
    const list=await (await fetch(base+'/api/agents/schedule')).json();
    run=list.runs.find(r=>r.cronJobId===job.job.id);
    if(run && run.status!=='created')break;
    await new Promise(r=>setTimeout(r,150));
  }
  assert.equal(run?.status,'prompt_sent',JSON.stringify(run));
  try {
    assert.equal((await readFile(join(root,'schedule-proof'),'utf8')).trim(),'once');
    const list=await (await fetch(base+'/api/agents/schedule')).json();
    assert.equal(list.runs.filter(r=>r.cronJobId===job.job.id).length,1);
  } finally { await post('/api/agents/native/'+run.sessionId,{id:crypto.randomUUID(),kind:'close'}); }
  await fetch(base+'/api/orchestration/state');
  const tool=await scopedClient(id);
  const catalog=await tool('loom_subagent_catalog',{});
  assert.ok(catalog.clis.some(c=>c.id==='claude' && c.installed));
  const child=await tool('loom_subagent_spawn',{role:'fixture',cli:'claude',task:'Reply to this fixture'});
  try {
    assert.equal(child.parent_id,id);assert.equal(child.task_sent,true);
    const tree=await tool('loom_subagent_list',{});
    assert.ok(tree.nodes.some(n=>n.session_id===child.session_id && n.runtime==='loom'));
    const wait=await tool('loom_subagent_wait',{session_ids:[child.session_id],timeout_sec:3});
    assert.equal(wait.outcomes[0].signal,'blocked');
    const childRoute='/api/agents/native/'+child.session_id;
    const log=await (await fetch(base+childRoute)).json();
    const ask=log.events.find(e=>e.kind==='request');
    assert.ok(ask);await post(childRoute,{id:crypto.randomUUID(),kind:'answer',key:ask.key,text:'deny'});
    const result=await tool('loom_subagent_wait',{session_ids:[child.session_id],timeout_sec:3});
    assert.equal(result.outcomes[0].signal,'idle');
    const read=await tool('loom_subagent_read',{session_id:child.session_id,mode:'full'});
    assert.equal(read.source,'loom');assert.match(read.response,/Recovered/);
    const sent=await tool('loom_subagent_send',{session_id:child.session_id,message:'Next fixture turn',wait:true,timeout_sec:3});
    assert.equal(sent.delivered,true);assert.equal(sent.signal,'blocked');
    await tool('loom_subagent_stop',{session_id:child.session_id});
  } finally {await post('/api/agents/native/'+child.session_id,{id:crypto.randomUUID(),kind:'close'});}
  await checkPairedNode(page);
  assert.deepEqual(errors,[]);
  console.log('PASS native create, local slash, model select, multiline submit, pending decision across web restart, phone deny, Markdown, grid, inline terminal handoff scheduled shell delivery and scoped native MCP workers');
} finally {
  if(id && server?.exitCode===null)await post('/api/agents/native/'+id,{id:crypto.randomUUID(),kind:'close'}).catch(()=>{});
  await browser?.close();await stop();await rm(root,{recursive:true,force:true});
}
