// Real Stagehand + local Ollama, hand-authored expected destinations. No signed-in browser or course records.
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { mkdirSync, writeFileSync } from 'node:fs';
import { BrowserRuntime } from '../src/runtime.ts';
import { StagehandAdvisor } from '../src/stagehand-advisor.ts';
import { nav } from '../src/navigator.ts';
const cases = [
 {id:'installation',goal:'Find the installation guide for the library, not the release notes. Select one link.',correct:'Installation guide',wrong:'Release notes'},
 {id:'arabic',goal:'افتح شرح الحلقات التكرارية، وليس صفحة المتغيرات. اختر رابطا واحدا.',correct:'الحلقات التكرارية',wrong:'المتغيرات'},
 {id:'context',goal:'Open the guide for configuring environment variables, rather than changing account settings.',correct:'Environment configuration guide',wrong:'Account settings'},
];
const rt=new BrowserRuntime();rt.headless=true;rt.cdpUrl='';
const advisor=new StagehandAdvisor();
process.env.APEX_STAGEHAND_ENABLED='1';
const server=createServer((req,res)=>{
 res.setHeader('Content-Type','text/html; charset=utf-8');
 const c=cases.find(c=>req.url==='/'+c.id);
 if(c) return res.end(`<main><h1>Documentation</h1><a href="/wrong">${c.wrong}</a><a href="/done/${c.id}">${c.correct}</a></main>`);
 res.end('<main><h1>Requested guide opened</h1></main>');
});
await new Promise<void>(resolve=>server.listen(0,'127.0.0.1',resolve));
const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
const s=await rt.session();const rows:unknown[]=[];const start=Date.now();
const output=new URL('../../docs/eval/stagehand-live.json',import.meta.url);
mkdirSync(new URL('../../docs/eval/',import.meta.url),{recursive:true});
const save=()=>writeFileSync(output,JSON.stringify({created_at:new Date().toISOString(),sdk:'4.5.0',model:process.env.APEX_STAGEHAND_MODEL||'qwen2.5-coder:3b',methodology:'Real Chromium + Stagehand + Ollama. Hand-authored expected destination. Deterministic named-locator baseline is NOT an equivalent reasoning benchmark. Three examples cannot establish general superiority or p95/p99.',rows},null,2)+'\n');
try{
 for(const c of cases){
  if(Date.now()-start>240000) {rows.push({id:c.id,status:'overall_deadline'});save();continue;}
  console.log('heartbeat: starting '+c.id);
  await s.page.goto(base+'/'+c.id);
  const b0=performance.now();const baseline=await nav(rt,{op:'interact',target:{role:'link',name:c.correct,exact:true},action:'click',policy:'autonomous',timeout_ms:5000});
  const baseline_ms=Math.round(performance.now()-b0);const baseline_verified=s.page.url()===base+'/done/'+c.id;
  await s.page.goto(base+'/'+c.id);const t0=performance.now();
  try{
   const proposal=await advisor.call(rt,{op:'suggest',objective:c.goal,timeout_ms:65000}) as any;
   if(proposal.outcome!=='proposed') {rows.push({id:c.id,baseline_ms,baseline_verified,proposal,outcome:'no_unique_proposal',total_ms:Math.round(performance.now()-t0)});save();continue;}
   // Independent oracle rejects incorrect target before performing a click.
   if(proposal.element.name!==c.correct) {rows.push({id:c.id,baseline_ms,baseline_verified,outcome:'wrong_target',selected:proposal.element.name,metrics:proposal.metrics,total_ms:Math.round(performance.now()-t0)});save();continue;}
   const result=await advisor.call(rt,{op:'execute',token:proposal.token,expected_url:base+'/done/'+c.id,timeout_ms:5000}) as any;
   rows.push({id:c.id,baseline_ms,baseline_verified,baseline_outcome:(baseline as Record<string,unknown>).outcome,outcome:result.outcome,verified:result.verified,selected:proposal.element,metrics:proposal.metrics,evidence:result.evidence,total_ms:Math.round(performance.now()-t0)});
  }catch(e){rows.push({id:c.id,baseline_ms,baseline_verified,outcome:'error',error:e instanceof Error?e.message:'error',total_ms:Math.round(performance.now()-t0)});}
  save();console.log(JSON.stringify(rows.at(-1)));
 }
}finally{save();await rt.close();server.closeAllConnections();server.close();}
