import assert from 'node:assert/strict';
import { after, before, beforeEach, test } from 'node:test';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { BrowserRuntime } from '../src/runtime.ts';
import { StagehandAdvisor, mirrorHTML, runStagehand } from '../src/stagehand-advisor.ts';
import type { Selector, MirrorInput } from '../src/stagehand-advisor.ts';
import { createApp } from '../src/server.ts';

const rt = new BrowserRuntime(); rt.headless = true; rt.cdpUrl = '';
let origin = '', clicks = 0;
const lab = createServer((req,res) => {
 res.setHeader('Content-Type','text/html; charset=utf-8');
 if (req.url === '/done') return res.end('<main><h1>Destination reached</h1></main>');
 res.end(`<main><h1>Navigation lab</h1><a href="/done">Open lesson</a><button onclick="this.textContent='Saved';document.querySelector('#result').textContent='Save confirmed'">Save draft</button><p id="result"></p><a href="/logout">Log out</a><button hidden>Hidden control</button><input hidden type="password" value="do-not-leak"><button disabled>Disabled control</button><a href="/exam">Start exam</a><button onclick="fetch('/count',{method:'POST'})">Counter</button><script>document.querySelectorAll('button').forEach(b=>b.addEventListener('click',()=>window.clicked=(window.clicked||0)+1))</script></main>`);
 if (req.url === '/count') clicks++;
});
const servers: import('node:http').Server[] = [];
const listen = async (s: import('node:http').Server) => { servers.push(s); await new Promise<void>(r=>s.listen(0,'127.0.0.1',r));return `http://127.0.0.1:${(s.address() as AddressInfo).port}`; };
before(async()=>{origin=await listen(lab);});
beforeEach(async()=>{ process.env.APEX_STAGEHAND_ENABLED='1';rt.resume(); const s=await rt.session();await s.page.goto(origin);});
after(async()=>{await rt.close();for(const s of servers){s.closeAllConnections();s.close();}delete process.env.APEX_STAGEHAND_ENABLED;});
const selector = (label:string): Selector => async(input)=> {
 const m = new RegExp('⟦(e\\d+)⟧ '+label).exec(input.html);
 assert.ok(m,input.html);
 assert.ok(!input.html.includes('do-not-leak')&&!input.html.includes('Log out')&&!input.html.includes('Hidden control')&&!input.html.includes('Disabled control')&&!input.html.includes('Start exam'));
 return {refs:[m[1]],model:'mock-selector',calls:1,sdk:'mock',duration_ms:1};
};
const propose = (a:StagehandAdvisor) => a.call(rt,{op:'suggest',objective:'open the lesson'});

test('grounded proposal does not click; intended destination verifies exactly; replay cannot act twice',async()=>{
 const a=new StagehandAdvisor(selector('Open lesson'));const p=await propose(a) as any;
 assert.equal(p.outcome,'proposed');assert.equal((await rt.session()).page.url(),origin+'/');
 const r=await a.call(rt,{op:'execute',token:p.token,expected_url:origin+'/done'}) as any;
 assert.equal(r.outcome,'verified');assert.equal(r.evidence.element.name,'Open lesson');assert.equal(r.evidence.after.url,origin+'/done');
 await assert.rejects(a.call(rt,{op:'execute',token:p.token,expected_url:origin+'/done'}),/consumed/);
});
test('a DOM change is not success unless intended visible feedback appears',async()=>{
 const a=new StagehandAdvisor(selector('Save draft'));const p=await propose(a) as any;
 const r=await a.call(rt,{op:'execute',token:p.token,expected_text:'Save confirmed'}) as any;
 assert.equal(r.outcome,'verified');assert.equal(r.evidence.before.url,r.evidence.after.url);
});
test('delayed or missing feedback is unknown, not failure; token consumed without automatic retry',async()=>{
 const a=new StagehandAdvisor(selector('Counter'));const p=await propose(a) as any;
 const r=await a.call(rt,{op:'execute',token:p.token,expected_text:'never appears',timeout_ms:100}) as any;
 assert.equal(r.outcome,'unknown');assert.equal(await (await rt.session()).page.evaluate(()=> (window as any).clicked),1);
 await assert.rejects(a.call(rt,{op:'execute',token:p.token,expected_text:'never appears'}),/consumed/);
});
test('wrong destination is an unexpected transition, never verified',async()=>{
 const a=new StagehandAdvisor(selector('Open lesson'));const p=await propose(a) as any;
 const r=await a.call(rt,{op:'execute',token:p.token,expected_url:origin+'/wrong',timeout_ms:100}) as any;
 assert.equal(r.outcome,'unexpected_transition');assert.equal(r.verified,false);
});
test('changed link destination invalidates a proposal before click',async()=>{
 const a=new StagehandAdvisor(selector('Open lesson'));const p=await propose(a) as any;
 await (await rt.session()).page.locator('a').first().evaluate(el=>el.setAttribute('href','/logout'));
 await assert.rejects(a.call(rt,{op:'execute',token:p.token,expected_url:origin+'/done'}),/page changed/);
 assert.equal((await rt.session()).page.url(),origin+'/');
});
test('rerender during inference invalidates advice',async()=>{
 const a=new StagehandAdvisor(async input=>{await (await rt.session()).page.locator('h1').evaluate(el=>el.textContent='Changed layout');return selector('Open lesson')(input,new AbortController().signal);});
 await assert.rejects(propose(a),/page changed during inference/);
});
test('multiple candidates remain ambiguous; arbitrary model refs rejected',async()=>{
 const a=new StagehandAdvisor(async input=>({refs:input.refs.slice(0,2),model:'mock',calls:1,sdk:'mock',duration_ms:0}));
 assert.equal((await propose(a) as any).outcome,'ambiguous');
 const bad=new StagehandAdvisor(async()=>({refs:['e9999'],model:'mock',calls:1,sdk:'mock',duration_ms:0}));
 await assert.rejects(propose(bad),/unobserved/);
});
test('no action without a new intended postcondition',async()=>{
 const a=new StagehandAdvisor(selector('Open lesson'));const p=await propose(a) as any;
 await assert.rejects(a.call(rt,{op:'execute',token:p.token}),/expected_url or/);
 await assert.rejects(a.call(rt,{op:'execute',token:p.token,expected_text:'Navigation lab'}),/already visible/);
});
test('disabled by default, invalid budgets and emergency stop enforced',async()=>{
 const a=new StagehandAdvisor(selector('Open lesson'));
 delete process.env.APEX_STAGEHAND_ENABLED;await assert.rejects(propose(a),/enable APEX/);
 process.env.APEX_STAGEHAND_ENABLED='1';await assert.rejects(a.call(rt,{op:'suggest',objective:'x',timeout_ms:Infinity}),/timeout_ms/);
 rt.stop();await assert.rejects(propose(a),/stopped/);
});
test('assessment and sign-in contexts excluded',async()=>{
 const s=await rt.session();const a=new StagehandAdvisor(selector('Open lesson'));
 await s.page.goto(origin+'/review');await assert.rejects(propose(a),/assessment/);
 await s.page.goto(origin);await s.page.locator('input').evaluate(el=>(el as HTMLInputElement).type='password');
 // The fixture password input is intentionally visible: remove it for ordinary navigation tests (see beforeEach).
 await s.page.locator('input').evaluate(el=>(el as HTMLInputElement).hidden=false);
 await assert.rejects(propose(a),/sign-in/);
});
test('mirror escapes hostile markup and never contains control values or live hrefs',()=>{
 const html=mirrorHTML([{ref:'e1',role:'button',tag:'button',name:'<img src=x onerror=alert(1)>',nth:0,value:'private',href:'https://example.com/?token=private'}]);
 assert.ok(!html.includes('<img')&&!html.includes('private')&&!html.includes('https://'));assert.ok(html.includes('&lt;img'));
});
test('HTTP adapter is lease protected; status available only to its controller',async()=>{
 const api=await listen(createApp(rt,{advisor:new StagehandAdvisor(selector('Open lesson'))}));
 const post=async(path:string,b:unknown,token?:string)=>fetch(api+path,{method:'POST',headers:{'Content-Type':'application/json',...(token?{'x-apex-lease':token}:{})},body:JSON.stringify(b)});
 const lease=await (await post('/v1/lease',{op:'acquire',owner:'test'})).json() as any;
 assert.equal((await post('/v1/advisor',{op:'suggest',objective:'open'})).status,423);
 assert.equal((await post('/v1/advisor',{op:'status'},lease.token)).status,200);
});
test('worker deadline cancels a pre-aborted inference without touching live browser',async()=>{
 const c=new AbortController();c.abort();
 await assert.rejects(runStagehand({objective:'open',html:'<main/>',refs:[],timeout_ms:1000},c.signal),/cancelled/);
});

test('cancellation while queued prevents a later surprise action',async()=>{
 const a=new StagehandAdvisor(selector('Open lesson'));
 const p=await propose(a) as any;
 const s=await rt.session();let release!:()=>void;
 const gate=new Promise<void>(resolve=>{release=resolve;});
 const blocker=rt.enqueue(s,()=>gate);
 const abort=new AbortController();
 const attempted=a.call(rt,{op:'execute',token:p.token,expected_url:origin+'/done'},abort.signal);
 abort.abort();release();await blocker;
 await assert.rejects(attempted,/cancelled/);
 assert.equal(s.page.url(),origin+'/');
});
test('cancelling an in-progress suggestion reaches the selector and never clicks',async()=>{
 const abort=new AbortController();let called!:()=>void;
 const started=new Promise<void>(r=>{called=r;});
 const a=new StagehandAdvisor(async(_input,signal)=>{
  called();return new Promise((_,reject)=>signal.addEventListener('abort',()=>reject(new Error('inference cancelled')),{once:true}));
 });
 const attempted=a.call(rt,{op:'suggest',objective:'open the lesson'},abort.signal);
 await started;abort.abort();await assert.rejects(attempted,/cancelled/);
 assert.equal((await rt.session()).page.url(),origin+'/');
});
