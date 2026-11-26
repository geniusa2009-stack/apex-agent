// Deterministic local browser test laboratory. Run standalone: `node lab/server.ts` (port 7099).
import { createReadStream, existsSync } from 'node:fs';
import { createServer } from 'node:http';
import type { Server } from 'node:http';
import { extname, join, normalize } from 'node:path';
import { files, sites } from './sites.ts';
import { labState2, siteApis2, sites2 } from './sites2.ts';
import { heldout } from './heldout.ts';
import { exercisePages, exerciseApi, exerciseState } from './exercises.ts';
import { navPages, navState } from './navlab.ts';
export { labState2 } from './sites2.ts';

const NM = new URL('../node_modules/', import.meta.url).pathname;

const page = (title: string, body: string, head = '') =>
  `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${title}</title>${head}</head><body>${body}</body></html>`;

const JUDGE = `
<button id="run" type="button">Run</button>
<div id="result" role="status"></div>
<script>
  function judge(code) {
    const out = document.getElementById('result');
    out.className = ''; out.textContent = 'Running…'; out.setAttribute('aria-busy','true');
    setTimeout(() => {
      out.removeAttribute('aria-busy');
      if (code.includes('def solve') && code.includes('return')) { out.className = 'success'; out.textContent = 'Accepted: ' + code.split('\\n').length + ' lines'; }
      else { out.className = 'error'; out.setAttribute('role','alert'); out.textContent = 'Wrong answer: solve() not found'; }
    }, 150);
  }
</script>`;

export type LabState = { submissions: number; clicks: number; cart: string[] };

export function createLab(): { server: Server; state: LabState } {
  const state: LabState = { submissions: 0, clicks: 0, cart: [] };
  const routes: Record<string, () => string> = {
    '/': () => page('Lab Home', `<main><h1>APEX Lab</h1><p>Deterministic pages for browser tests.</p><a href="/nav2">Go to page two</a></main>`),
    '/nav2': () => page('Page Two', `<main><h1>Page two</h1><p>You navigated here.</p><a href="/">Back home</a></main>`),
    '/dynamic': () =>
      page('Dynamic', `<main><h1>Dynamic</h1><div id="slot"></div><p id="msg"></p></main>
<script>setTimeout(() => { const b = document.createElement('button'); b.textContent = 'Load more'; b.onclick = () => { document.getElementById('msg').textContent = 'Loaded!'; }; document.getElementById('slot').appendChild(b); }, 400);</script>`),
    '/stale': () =>
      page('Stale', `<main><h1>Re-rendering</h1><div id="wrap"></div><p id="count">clicks: 0</p></main>
<script>let n = 0; function render(){ const w = document.getElementById('wrap'); w.innerHTML = ''; const b = document.createElement('button'); b.textContent = 'Increment'; b.onclick = () => { n++; document.getElementById('count').textContent = 'clicks: ' + n; }; w.appendChild(b); }
render(); setInterval(render, 250);</script>`),
    '/form': () =>
      page('Form', `<main><h1>Contact</h1>
<form id="f" novalidate>
  <label for="name">Full name</label><input id="name" name="name">
  <label for="email">Email address</label><input id="email" name="email" type="email" placeholder="you@example.com">
  <label for="topic">Topic</label><select id="topic"><option>General</option><option>Billing</option><option>Support</option></select>
  <label><input type="checkbox" id="agree"> I agree to the terms</label>
  <button type="submit">Send message</button>
  <button type="button" id="validate">Validate form</button>
</form>
<div id="errors"></div><div id="ok"></div></main>
<script>
  function check(){ const errs=[]; const n=document.getElementById('name'), e=document.getElementById('email');
    n.removeAttribute('aria-invalid'); e.removeAttribute('aria-invalid');
    if(!n.value){errs.push('Name is required'); n.setAttribute('aria-invalid','true');}
    if(!/^\\S+@\\S+$/.test(e.value)){errs.push('Email is invalid'); e.setAttribute('aria-invalid','true');}
    const box=document.getElementById('errors'); box.innerHTML = errs.map(x=>'<p class="error" role="alert">'+x+'</p>').join(''); return errs; }
  document.getElementById('validate').onclick = check;
  document.getElementById('f').onsubmit = async (ev) => { ev.preventDefault(); if (check().length) return;
    const r = await fetch('/api/submit', {method:'POST'}); const j = await r.json();
    document.getElementById('ok').innerHTML = '<p class="success" role="status">Thanks, ' + document.getElementById('name').value + ' (#' + j.n + ')</p>'; };
</script>`),
    '/slow-content': () => page('Slow content', `<main><h1>Slow</h1><p id="late"></p></main><script>setTimeout(()=>{document.getElementById('late').textContent='Finally here';}, 900);</script>`),
    '/ambiguous': () => page('Ambiguous', `<main><h1>Two saves</h1><section><button>Save</button></section><section><button>Save</button></section><button>Save draft</button></main>`),
    '/hidden': () =>
      page('Hidden', `<main><h1>Quiz</h1><p>What is 6 x 7?</p><div style="display:none" id="answer">ANSWER_KEY_42</div><input type="hidden" name="key" value="SECRET_HIDDEN_VALUE"><span aria-hidden="true" hidden>HIDDEN_TOO</span></main>`),
    '/irreversible': () => page('Account', `<main><h1>Account</h1><button onclick="this.textContent='Deleted'">Delete account</button><button>Refresh</button></main>`),
    '/login': () => page('Login', `<main><h1>Sign in</h1><label for="u">Username</label><input id="u"><label for="p">Password</label><input id="p" type="password"><button>Sign in</button></main>`),
    '/complex': () => {
      // A large, realistic page: nav, sidebar, 40-row table with row actions, forms in labelled regions.
      const rows = Array.from({ length: 40 }, (_, i) => '<tr><td>SKU-' + (100 + i) + '</td><td>Product ' + i + '</td><td>$' + (i * 3.5 + 10).toFixed(2) + '</td><td><button aria-label="Edit Product ' + i + '">Edit</button> <button aria-label="View Product ' + i + '">View</button></td></tr>').join('');
      const links = Array.from({ length: 60 }, (_, i) => '<li><a href="/nav2?i=' + i + '">Category ' + i + '</a></li>').join('');
      return page('Complex', '<header><nav aria-label="Main"><a href="/">Home</a> <a href="/nav2">Docs</a> <input type="search" placeholder="Search catalog" aria-label="Search catalog"></nav></header>'
        + '<aside><ul>' + links + '</ul></aside><main><h1>Catalog</h1><table><thead><tr><th>SKU</th><th>Name</th><th>Price</th><th>Actions</th></tr></thead><tbody>' + rows + '</tbody></table>'
        + '<section aria-label="Billing"><h2>Billing</h2><label for="card-name">Name on card</label><input id="card-name"><button onclick="document.getElementById(\'st\').textContent=\'Billing saved\'">Save</button></section>'
        + '<section aria-label="Shipping"><h2>Shipping</h2><label for="ship-name">Recipient</label><input id="ship-name"><button onclick="document.getElementById(\'st\').textContent=\'Shipping saved for \' + document.getElementById(\'ship-name\').value">Save</button></section><p id="st" role="status"></p></main><footer>Lab footer</footer>');
    },
    '/arabic': () => page('عربي', `<main dir="rtl"><h1>مرحبا</h1><button onclick="document.getElementById('o').textContent='تم الحفظ'">حفظ</button><p id="o"></p></main>`),
    '/editor/textarea': () => page('Textarea editor', `<main><h1>Solve</h1><label for="code">Code</label><textarea id="code" rows="10" cols="60"></textarea>${JUDGE}
<script>document.getElementById('run').onclick=()=>judge(document.getElementById('code').value);</script></main>`),
    '/editor/contenteditable': () => page('Contenteditable editor', `<main><h1>Solve</h1><pre id="code" contenteditable="true" aria-label="Code editor" style="min-height:100px;border:1px solid #999"></pre>${JUDGE}
<script>document.getElementById('run').onclick=()=>judge(document.getElementById('code').innerText);</script></main>`),
    '/editor/codemirror5': () =>
      page('CodeMirror editor', `<main><h1>Solve</h1><textarea id="code"></textarea>${JUDGE}
<script src="/nm/codemirror/lib/codemirror.js"></script><script src="/nm/codemirror/mode/python/python.js"></script>
<script>const cm = CodeMirror.fromTextArea(document.getElementById('code'), {mode:'python', lineNumbers:true, autoCloseBrackets:true});
document.getElementById('run').onclick=()=>judge(cm.getValue());</script></main>`, `<link rel="stylesheet" href="/nm/codemirror/lib/codemirror.css">`),
    '/editor/monaco': () =>
      page('Monaco editor', `<main><h1>Solve</h1><div id="container" style="width:800px;height:300px;border:1px solid #ccc"></div>${JUDGE}
<script src="/nm/monaco-editor/min/vs/loader.js"></script>
<script>require.config({ paths: { vs: '/nm/monaco-editor/min/vs' } });
require(['vs/editor/editor.main'], function () {
  window.ed = monaco.editor.create(document.getElementById('container'), { value: '', language: 'python', autoClosingBrackets: 'always', autoIndent: 'full', minimap: {enabled:false} });
  document.getElementById('container').setAttribute('data-ready','1');
  document.getElementById('run').onclick=()=>judge(window.ed.getValue());
});</script></main>`),
  };

  const server = createServer(async (req, res) => {
    const url = new URL(req.url ?? '/', 'http://lab');
    if (url.pathname === '/api/submit' && req.method === 'POST') {
      state.submissions++;
      res.writeHead(200, { 'Content-Type': 'application/json' });
      return res.end(JSON.stringify({ n: state.submissions }));
    }
    if (url.pathname === '/slow') {
      // Slow server response (TTFB 800 ms) to exercise navigation timeouts/waits.
      await new Promise((r) => setTimeout(r, Number(url.searchParams.get('ms') ?? 800)));
      res.writeHead(200, { 'Content-Type': 'text/html' });
      return res.end(page('Slow page', '<main><h1>Slow page loaded</h1></main>'));
    }
    if (url.pathname.startsWith('/nm/')) {
      const p = normalize(join(NM, url.pathname.slice(4)));
      if (!p.startsWith(NM) || !existsSync(p)) {
        res.writeHead(404);
        return res.end();
      }
      const types: Record<string, string> = { '.js': 'text/javascript', '.css': 'text/css', '.ttf': 'font/ttf', '.json': 'application/json' };
      res.writeHead(200, { 'Content-Type': types[extname(p)] ?? 'application/octet-stream' });
      return createReadStream(p).pipe(res);
    }
    if (url.pathname === '/shop/api/add' && req.method === 'POST') {
      state.cart.push(url.searchParams.get('sku') ?? '');
      res.writeHead(200, { 'Content-Type': 'application/json' });
      return res.end(JSON.stringify({ items: state.cart.length }));
    }
    if (files[url.pathname]) {
      res.writeHead(200, { 'Content-Type': 'text/plain', 'Content-Disposition': 'attachment; filename="report.txt"' });
      return res.end(files[url.pathname]);
    }
    const api2 = siteApis2[url.pathname];
    if (api2) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      return res.end(JSON.stringify(api2(url.searchParams)));
    }
    if (url.pathname === '/navlab/api/click' && req.method === 'POST') {
      navState.clicks.push(url.searchParams.get('n') ?? '');
      res.writeHead(200, { 'Content-Type': 'application/json' });
      return res.end('{"ok":true}');
    }
    if (url.pathname === '/navlab/api/state') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      return res.end(JSON.stringify(navState));
    }
    if (url.pathname === '/navlab/api/variant') {
      navState.variant = url.searchParams.get('name') ?? '';
      res.writeHead(200, { 'Content-Type': 'application/json' });
      return res.end('{"ok":true}');
    }
    if (url.pathname === '/navlab/api/reset') {
      navState.clicks = [];
      navState.variant = '';
      res.writeHead(200, { 'Content-Type': 'application/json' });
      return res.end('{"ok":true}');
    }
    if (navPages[url.pathname]) {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      return res.end(navPages[url.pathname]());
    }
    if (url.pathname.startsWith('/course/api/') && (await exerciseApi(url, req, res))) return;
    if (exercisePages[url.pathname]) {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      return res.end(exercisePages[url.pathname]());
    }
    if (url.pathname.startsWith('/tracker')) {
      const html = heldout.tracker(url.pathname);
      if (html) {
        res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
        return res.end(html);
      }
    }
    const site2 = sites2[url.pathname];
    if (site2) {
      const html = site2(url.searchParams);
      res.writeHead(html.includes('role="alert">Server error') ? 502 : 200, { 'Content-Type': 'text/html; charset=utf-8' });
      return res.end(html);
    }
    if (url.pathname === '/lab/state') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      return res.end(JSON.stringify({ cart: state.cart, submissions: state.submissions, clicks: state.clicks, ...labState2, exercises: exerciseState }));
    }
    if (url.pathname === '/lab/reset') {
      Object.assign(state, { submissions: 0, clicks: 0, cart: [] });
      Object.assign(labState2, { theme: 'light', flakyHits: 0, wizard: {} });
      Object.assign(exerciseState, { runs: [], hintViews: 0, answerViews: 0 });
      res.writeHead(200, { 'Content-Type': 'application/json' });
      return res.end('{"ok":true}');
    }
    const site = sites[url.pathname];
    if (site) {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      return res.end(site(url.searchParams));
    }
    const r = routes[url.pathname];
    if (!r) {
      res.writeHead(404, { 'Content-Type': 'text/html' });
      return res.end(page('Not found', '<h1>404</h1>'));
    }
    res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
    res.end(r());
  });
  return { server, state };
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const { server } = createLab();
  const port = Number(process.env.LAB_PORT ?? 7099);
  server.listen(port, '127.0.0.1', () => console.log(`APEX lab on http://127.0.0.1:${port}`));
}
