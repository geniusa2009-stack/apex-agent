import assert from 'node:assert/strict';
import { before, after, test } from 'node:test';
import type { AddressInfo } from 'node:net';
import { createLab } from '../lab/server.ts';
import { BrowserRuntime } from '../src/runtime.ts';
import { inspect } from '../src/navigator.ts';
const rt=new BrowserRuntime();rt.headless=true;rt.cdpUrl='';
const lab=createLab().server;let base='';
before(async()=>{await new Promise<void>(r=>lab.listen(0,'127.0.0.1',r));base=`http://127.0.0.1:${(lab.address() as AddressInfo).port}`;});
after(async()=>{await rt.close();lab.closeAllConnections();lab.close();});
test('dropdown options do not turn an ordinary UI-controls page into a question',async()=>{
 const {page}=await rt.session();await page.goto(base+'/navlab/controls');
 assert.equal((await inspect(page)).page_kind,'content');
 await page.getByRole('button',{name:'Choose level'}).click();
 assert.equal((await inspect(page)).page_kind,'content');
});
test('radio choices remain question pages even when their input is visually drawn by labels',async()=>{
 const {page}=await rt.session();await page.goto(base+'/navlab/drawn-radios');
 assert.equal((await inspect(page)).page_kind,'question');
});
test('standalone role-option answers remain question pages',async()=>{
 const {page}=await rt.session();await page.goto(base+'/');
 await page.setContent('<main><h1>Choose an answer</h1><div role="option">A</div><div role="option">B</div></main>');
 assert.equal((await inspect(page)).page_kind,'question');
});
test('a graded page is still an assessment even if it contains a dropdown',async()=>{
 const {page}=await rt.session();await page.goto(base+'/navlab/course/test');
 await page.setContent('<main><h1>Final exam</h1><div role="listbox"><div role="option">A</div><div role="option">B</div></div></main>');
 assert.equal((await inspect(page)).page_kind,'assessment');
});
