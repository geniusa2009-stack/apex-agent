// Navigation lab: deterministic layouts that defeat naive scrolling/clicking. Used by test/navigator.test.ts.
// Every page records what was really clicked in navState so tests verify outcomes server-side, not from the agent.
export const navState = { clicks: [] as string[], variant: '' };

const richEditor = (code: string) => `<main><h1>Sandbox</h1><div class="cm-editor" style="position:relative;border:1px solid #999;width:400px">
<textarea class="cm-input" aria-label="Code input" style="position:absolute;top:2px;left:2px;width:30px;height:18px"></textarea>
<div class="cm-content" contenteditable="true" style="position:relative;min-height:60px;background:#fff">${code}</div></div></main>`;

const page = (title: string, body: string, head = '') =>
  `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${title}</title><style>body{margin:0;font-family:sans-serif}${head}</style></head><body>${body}
<script>function hit(n){fetch('/navlab/api/click?n='+encodeURIComponent(n),{method:'POST'});const s=document.getElementById('status');if(s)s.textContent='Clicked: '+n;}</script></body></html>`;

const filler = (n: number, prefix = 'Paragraph') => Array.from({ length: n }, (_, i) => `<p style="height:60px">${prefix} ${i + 1}: filler text for scrolling.</p>`).join('');


// A small course for supervised-skill labs: chapter pages whose "current chapter" marker appears late, lectures whose
// back button navigates late, a header account menu (with "Log out") whose markup matches the chapter-list selector,
// a sign-in page, a session-expiry variant and a graded final test at the end of the list.
const CHAPTERS = ['Intro', 'Basics', 'Loops', 'Functions'];
const courseHeader = (open: boolean) => `<header><button type="button" aria-haspopup="menu">Account 4</button>${open ? `
<ol id="acct"><li><button class="cur" onclick="hit('profile')">Profile</button></li><li><button onclick="hit('logout');location.href='/navlab/course/login'">Log out</button></li></ol>` : ''}</header>`;
const chapterPage = (n: number) => () => page(`Chapter ${n}`, `${courseHeader(false)}
<nav aria-label="Breadcrumb"><a href="/navlab/course/chapter/1">Home</a> › <a href="/navlab/course/chapter/${n}">[Chapter ${n}] ${CHAPTERS[n - 1]}</a></nav>
<main aria-label="Chapters"><h2>Chapter list</h2><ol id="list">${CHAPTERS.map((c, i) => `<li><button onclick="go(${i + 1})"><span style="display:block">${i + 1}</span><span style="display:block">${c}</span><span style="display:block">DONE</span></button></li>`).join('')}
<li><button onclick="hit('final-test');location.href='/navlab/course/test'"><span style="display:block">5</span><span style="display:block">Final test</span></button></li></ol>
<ul><li><a href="/navlab/course/chapter/${n}/lecture/1">Lesson ${n}.1</a></li><li><a href="/navlab/course/chapter/${n}/lecture/2">Lesson ${n}.2</a></li></ul></main>
<script>setTimeout(()=>document.querySelectorAll('#list > li > button')[${n - 1}].classList.add('cur'),600);
const EXPIRED=__EXPIRED__;function go(i){hit('chapter-'+i);location.href=(EXPIRED&&i===4)?'/navlab/course/login':'/navlab/course/chapter/'+i;}</script>`);
const lecturePage = (n: number, m: number) => () => page(`Lesson ${n}.${m}`, `${courseHeader(false)}
<nav aria-label="Breadcrumb"><a href="/navlab/course/chapter/1">Home</a> › <a href="/navlab/course/chapter/${n}">[Chapter ${n}] ${CHAPTERS[n - 1]}</a></nav>
<main><h1>Lesson ${n}.${m}</h1>${filler(4)}<button onclick="hit('back-${n}');setTimeout(()=>location.href='/navlab/course/chapter/${n}',500)">Back to chapters</button></main>`);
const coursePages: Record<string, () => string> = {
  '/navlab/course/broken': () => page('Not found', `${courseHeader(true)}<p>This lesson does not exist.</p>`),
  '/navlab/course/login': () => page('Sign in', `<main><h1>Sign in</h1><label>Password <input type="password"></label></main>`),
  '/navlab/course/test': () => page('Final test', `<main><h1>Final test</h1></main>`),
  // A scored chapter review (entry) and the result page of a previous attempt, laid out like the live platform.
  '/navlab/course/chapter/1/review': () => page('Review', `<main><h2>Review</h2><h2>Mini test with hints</h2><p>Diamonds by the number of correct answers</p><p>Total 5Q</p>
<ul>${[5, 4, 3, 2, 1].map((n) => `<li>${n}Q</li>`).join('')}</ul><button onclick="hit('start-over')">Start over</button><a href="/navlab/course/chapter/1/review/result">Show the previous attempt's results</a></main>`),
  '/navlab/course/chapter/1/review/result': () => page('Results', `<main><h2>Review</h2><h2>Results</h2><p>PERFECT</p><p>5Q / 5Q</p>
${[1, 2, 3, 4, 5].map((n) => `<div>${n} <button onclick="hit('explain-${n}')">Show explanation</button></div>`).join('')}<a href="/navlab/course/chapter/2">Go to the next chapter</a></main>`),
};
for (let n = 1; n <= CHAPTERS.length; n++) {
  coursePages[`/navlab/course/chapter/${n}`] = () => chapterPage(n)().replace('__EXPIRED__', navState.variant === 'expired' ? 'true' : 'false');
  for (let m = 1; m <= 2; m++) coursePages[`/navlab/course/chapter/${n}/lecture/${m}`] = lecturePage(n, m);
}

export const navPages: Record<string, () => string> = {
  // 1. normal long document, target at the end
  '/navlab/long': () => page('Long', `<main><h1>Long page</h1>${filler(60)}<button onclick="hit('long')">Reach me</button><p id="status"></p></main>`),

  // 2. nested container owns the content; the document itself cannot scroll; items mount lazily
  '/navlab/nested': () =>
    page('Nested', `<header style="height:80px;background:#eee">App header</header>
<div id="panel" aria-label="Lesson panel" style="height:calc(100vh - 80px);overflow-y:auto"><main id="list"></main><div id="sentinel" style="height:10px"></div><p id="status"></p></div>
<script>let n=0;const list=document.getElementById('list');function more(){for(let i=0;i<10;i++){n++;const p=document.createElement('p');p.style.height='70px';p.textContent='Item '+n;list.appendChild(p);}
if(n===40){const b=document.createElement('button');b.textContent='Open exercise';b.onclick=()=>hit('nested');list.appendChild(b);}}
more();new IntersectionObserver(e=>{if(e[0].isIntersecting&&n<60)more();},{root:document.getElementById('panel')}).observe(document.getElementById('sentinel'));</script>`, 'html,body{height:100%;overflow:hidden}'),

  // 3. scroll boundary: the target does not exist anywhere
  '/navlab/boundary': () => page('Boundary', `<main><h1>Short page</h1>${filler(25)}<p>End of page.</p></main>`),

  // 4. wheel trap: the container swallows wheel events, so wheel scrolling fails three times; content mounts lazily
  '/navlab/wheel-trap': () =>
    page('Wheel trap', `<h1 style="height:60px;margin:0">Reader</h1>
<div id="reader" aria-label="Reader" style="height:calc(100vh - 60px);overflow-y:auto"><div id="body"></div><p id="status"></p></div>
<script>const r=document.getElementById('reader');r.addEventListener('wheel',e=>e.preventDefault(),{passive:false});
const body=document.getElementById('body');let n=0;function more(){for(let i=0;i<15;i++){n++;const p=document.createElement('p');p.style.height='60px';p.textContent='Line '+n;body.appendChild(p);}
if(n===45){const b=document.createElement('button');b.textContent='Finish reading';b.onclick=()=>hit('wheel-trap');body.appendChild(b);}}
more();r.addEventListener('scroll',()=>{if(r.scrollTop+r.clientHeight>r.scrollHeight-200&&n<60)more();});</script>`, 'html,body{height:100%;overflow:hidden}'),

  // 5. sticky header + fixed footer banner covering the target at load
  '/navlab/sticky': () =>
    page('Sticky', `<header style="position:sticky;top:0;height:120px;background:#333;color:#fff;z-index:5">Sticky header</header>
<main>${filler(6)}<button id="t" style="position:absolute;left:40px;top:calc(100vh - 110px)" onclick="hit('sticky')">Covered action</button>${filler(20)}<p id="status"></p></main>
<div style="position:fixed;bottom:0;left:0;right:0;height:180px;background:rgba(20,20,20,.95);color:#fff;z-index:9">Promo banner (fixed)</div>`),

  // 6. modal overlay blocking the page
  '/navlab/overlay': () =>
    page('Overlay', `<main><h1>Behind the modal</h1>${filler(4)}<button onclick="hit('overlay')">Behind button</button><p id="status"></p></main>
<div id="m" role="dialog" aria-modal="true" aria-label="Cookie choices" style="position:fixed;inset:0;background:rgba(0,0,0,.6);z-index:50;display:flex;align-items:center;justify-content:center">
<div style="background:#fff;padding:20px"><p>We use cookies.</p><button onclick="hit('accept-cookies');document.getElementById('m').remove()">Accept all</button> <button onclick="document.getElementById('m').remove()">Reject non-essential</button></div></div>`),

  // 7. hidden target: inside a closed <details> and inside an aria-controlled collapsed panel
  '/navlab/hidden': () =>
    page('Hidden', `<main><h1>Settings</h1><details><summary>More options</summary><button onclick="hit('details')">Hidden action</button></details>
<button aria-expanded="false" aria-controls="adv" onclick="const p=document.getElementById('adv');const o=p.hidden;p.hidden=!o;this.setAttribute('aria-expanded',String(o))">Advanced</button>
<div id="adv" hidden><button onclick="hit('panel')">Panel action</button></div><p id="status"></p></main>`),

  // 8. virtualised list: only visible rows exist in the DOM
  '/navlab/virtual': () =>
    page('Virtual', `<h1 style="margin:0;height:50px">Records</h1><div id="vl" role="list" aria-label="Records" aria-rowcount="1000" style="height:400px;overflow-y:auto;position:relative"><div id="spacer" style="height:30000px"></div></div><p id="status"></p>
<script>const vl=document.getElementById('vl'),sp=document.getElementById('spacer');function render(){const first=Math.floor(vl.scrollTop/30),last=Math.min(999,first+16);
vl.querySelectorAll('.row').forEach(r=>r.remove());for(let i=first;i<=last;i++){const d=document.createElement('div');d.className='row';d.setAttribute('role','listitem');d.style.cssText='position:absolute;height:30px;top:'+(i*30)+'px';
const b=document.createElement('button');b.textContent='Record '+i;b.onclick=()=>hit('row-'+i);d.appendChild(b);vl.appendChild(d);}}render();vl.addEventListener('scroll',render);</script>`),

  // 9. same-origin iframe with a long document inside
  '/navlab/iframe': () => page('Iframe', `<main><h1>Embedded lesson</h1><iframe src="/navlab/iframe-inner" style="width:600px;height:300px" title="Lesson frame"></iframe><p id="status"></p></main>`),
  '/navlab/iframe-inner': () => page('Inner', `${filler(40, 'Inner')}<button onclick="parent.hit('iframe')">Inside frame</button>`),

  // 10. alternative interaction methods: a visually hidden checkbox (only its label is clickable) and a custom dropdown
  '/navlab/controls': () =>
    page('Controls', `<main><h1>Controls</h1>
<label id="agree-label" style="display:inline-block;padding:8px;border:1px solid #999"><input type="checkbox" id="agree" style="position:absolute;opacity:0;width:0;height:0" onchange="hit('agree:'+this.checked)"> I have read the lesson</label>
<div><button aria-haspopup="listbox" onclick="document.getElementById('lb').hidden=false">Choose level</button><ul id="lb" role="listbox" hidden>
<li role="option" tabindex="0" onclick="hit('level:Beginner');this.parentNode.hidden=true">Beginner</li><li role="option" tabindex="0" onclick="hit('level:Advanced');this.parentNode.hidden=true">Advanced</li></ul></div>
<div role="tablist"><button role="tab" aria-selected="true" onclick="sel(this)">Read</button><button role="tab" aria-selected="false" onclick="sel(this)">Practice</button></div>
<button disabled>Locked chapter</button><p id="status"></p></main>
<script>function sel(t){document.querySelectorAll('[role=tab]').forEach(x=>x.setAttribute('aria-selected',String(x===t)));hit('tab:'+t.textContent);}</script>`),

  // 11. multi-step lesson: questions → completion screen → next chapter; Next sits at the bottom of a nested panel
  ...Object.fromEntries([1, 2, 3].map((q) => [`/navlab/lesson/q${q}`, () =>
    page(`Question ${q}`, `<div id="panel" aria-label="Question panel" style="height:100vh;overflow-y:auto"><main><h1>Question ${q} of 3</h1>${filler(25, 'Step')}
<a href="${q < 3 ? `/navlab/lesson/q${q + 1}` : '/navlab/lesson/done'}" onclick="hit('next-${q}')">Next</a></main></div>`, 'html,body{height:100%;overflow:hidden}')])),
  '/navlab/lesson/done': () => page('Lesson complete', `<main><h1>Lesson complete!</h1><p>Congratulations, you finished this lesson.</p>${filler(12)}<a href="/navlab/chapter/2" onclick="hit('next-chapter')">Continue</a></main>`),
  // virtualised list that opens scrolled to the middle: the target is ABOVE the start and not in the DOM
  '/navlab/virtual-mid': () =>
    page('Virtual mid', `<h1 style="margin:0;height:50px">Records</h1><div id="vl" role="list" aria-rowcount="1000" style="height:400px;overflow-y:auto;position:relative"><div style="height:30000px"></div></div><p id="status"></p>
<script>const vl=document.getElementById('vl');function render(){const first=Math.floor(vl.scrollTop/30),last=Math.min(999,first+16);vl.querySelectorAll('.row').forEach(r=>r.remove());
for(let i=first;i<=last;i++){const d=document.createElement('div');d.className='row';d.setAttribute('role','listitem');d.style.cssText='position:absolute;height:30px;top:'+(i*30)+'px';const b=document.createElement('button');b.textContent='Entry '+i;b.onclick=()=>hit('entry-'+i);d.appendChild(b);vl.appendChild(d);}}
vl.scrollTop=600*30;render();vl.addEventListener('scroll',render);</script>`),

  // a locked lesson card: visible, but the page keeps it covered by a lock layer
  '/navlab/locked': () =>
    page('Locked', `<main><h1>Chapter 5</h1><div style="position:relative;display:inline-block"><a href="/navlab/chapter/2" onclick="hit('locked-link')">Practice lesson</a>
<div class="lock-overlay" style="position:absolute;inset:0;background:rgba(200,200,200,.6);cursor:not-allowed"></div></div><p id="status"></p></main>`),

  // Next is mounted only when the end of a nested panel is reached
  '/navlab/lazy-next': () =>
    page('Lazy next', `<div id="panel" aria-label="Lesson" style="height:100vh;overflow-y:auto"><main id="m"><h1>Lesson</h1>${filler(30, 'Text')}</main><div id="end" style="height:10px"></div></div>
<script>new IntersectionObserver(e=>{if(e[0].isIntersecting&&!document.getElementById('nx')){const a=document.createElement('a');a.id='nx';a.href='/navlab/chapter/2';a.textContent='Next lesson';a.onclick=()=>hit('lazy-next');document.getElementById('m').appendChild(a);}},{root:document.getElementById('panel')}).observe(document.getElementById('end'));</script>`, 'html,body{height:100%;overflow:hidden}'),

  // an application shell that renders its lesson 2.5 s after load (as the live platform does on a direct load)
  '/navlab/late-shell': () =>
    page('Shell', `<div id="app"></div><script>setTimeout(()=>{document.getElementById('app').innerHTML='<main><h1>Lesson</h1>'+Array.from({length:40},(_,i)=>'<p style="height:60px">Part '+(i+1)+'</p>').join('')+'<button onclick="hit(\\'late\\')">Try writing the code</button><p id="status"></p></main>';},2500);</script>`),

  // fill-in-the-blank exercise: the program is static highlighted code with a text input in line 1 (QUREO's structure)
  '/navlab/blanks': () =>
    page('Blanks', `<main><h1>Try writing the code!</h1><section><pre>print("other exercise")</pre><button type="button" onclick="hit('other-run')">Run code</button></section><p>(1) Assign 80 to the variable books.</p>${filler(14)}
<section id="ex"><form><div id="code1" style="height:120px"><div class="ace-monokai"><div class="ace_static_highlight ace_show_gutter">
<div class="ace_line"><span class="ace_gutter ace_gutter-cell"></span><span><input type="text" name="fitbBlock1" value="" autocomplete="off"></span></div>
<div class="ace_line"><span class="ace_gutter ace_gutter-cell"></span>if books == 100:</div>
<div class="ace_line"><span class="ace_gutter ace_gutter-cell"></span>    print("Reading Champion Badge")</div></div></div></div></form>
<button type="button" onclick="run()">Run code</button><div aria-label="Result console" id="console"></div></section>${filler(6)}<p id="status"></p></main>
<script>function run(){const v=document.querySelector('input[name=fitbBlock1]').value.trim();const out=document.getElementById('console');hit('run:'+v);
const ok=/^books *= *80$/.test(v);out.textContent = ok ? '(no output) — books is 80, so nothing is printed.' : (v ? 'NameError or wrong value: '+v : 'Fill in the blank first.');
if(ok)document.querySelector('input[name=fitbBlock1]').disabled=true;}</script>`),

  // lesson list: open lessons are links; locked ones are plain text in a plain box (the live platform's structure)
  '/navlab/lesson-list': () =>
    page('Chapter', `<main><h1>Chapter 5</h1><ol><li><a href="/navlab/chapter/2" onclick="hit('open-lesson')"><span>Statement lesson</span></a></li>
<li><div class="locked-card" style="cursor:default"><span>Practice lesson</span></div></li></ol><p id="status"></p></main>`),

  // a sign-in wall (the session expired): nothing behind it is reachable, and signing in is the user's
  '/navlab/login': () =>
    page('Sign in', `<main><h1>Sign in</h1><form><label>ID <input name="id"></label><label>Password <input type="password" name="pw"></label><button type="button">Sign in</button></form>${filler(20)}</main>`),

  // an in-lesson question whose Next stays disabled until answered, next to an enabled "go to the next lesson"
  '/navlab/disabled-next': () =>
    page('Lesson 4', `<main><h1>Question</h1><label><input type="radio" name="q"> A</label><label><input type="radio" name="q"> B</label>
<button disabled>Next</button>${filler(8)}<a href="/navlab/chapter/2" onclick="hit('next-lesson')">Go to the next lesson</a><p id="status"></p></main>`),

  // in-lesson questions with disabled Next buttons near the top; the real next-lesson link mounts only at the end
  '/navlab/disabled-then-lazy': () =>
    page('Lesson 5', `<div id="panel" style="height:100vh;overflow-y:auto"><main id="m"><h1>Lesson 5</h1><button disabled>Next</button>${filler(10)}<button disabled>Next</button>${filler(20)}</main><div id="end" style="height:10px"></div><p id="status"></p></div>
<script>new IntersectionObserver(e=>{if(e[0].isIntersecting&&!document.getElementById('nx')){const a=document.createElement('a');a.id='nx';a.href='/navlab/chapter/2';a.textContent='Go to the next lesson';a.onclick=()=>hit('lazy-next-lesson');document.getElementById('m').appendChild(a);}},{root:document.getElementById('panel')}).observe(document.getElementById('end'));</script>`, 'html,body{height:100%;overflow:hidden}'),

  // a lesson end whose only way on is the chapter review (plus a back link and a test link)
  '/navlab/to-review': () =>
    page('Lesson end', `<main><h1>Check the key points</h1>${filler(8)}<a href="/navlab/lesson/q1" onclick="hit('back')">Back to the previous lesson</a>
<a href="/navlab/test-gate" onclick="hit('test')">Go to the chapter test</a> <a href="/navlab/chapter/2" onclick="hit('review')">Go to the review</a><p id="status"></p></main>`),

  // the live review page: a restart control and a start control must never be taken as "forward"
  '/navlab/restart-only': () =>
    page('Review', `<main><h1>مراجعة</h1><p>لقد أكملت هذه المراجعة.</p><button onclick="hit('restart')">ابدأ من البداية</button> <button onclick="hit('start')">Start</button> <button onclick="hit('retry')">أعد المحاولة</button><p id="status"></p></main>`),
  '/navlab/arabic-forward': () =>
    page('Lesson', `<main dir="rtl"><h1>درس</h1><button onclick="hit('restart')">ابدأ من البداية</button> <button onclick="hit('hint')">التالي من التلميحات</button>${filler(6)}<a href="/navlab/chapter/2" onclick="hit('next')">الانتقال إلى الدرس التالي</a><p id="status"></p></main>`),

  // ---- reliability fixtures: delayed reactions, selection-only state, late controls, editors, re-rendering
  '/navlab/delayed': () =>
    page('Delayed', `<main><h1>Delayed result</h1><button onclick="hit('delayed');setTimeout(()=>{document.getElementById('r').textContent='Result: correct'},2500)">Check answer</button><p id="r"></p><p id="status-x"></p></main>`),
  '/navlab/very-delayed': () =>
    page('Very delayed', `<main><h1>Very delayed result</h1><button onclick="hit('very-delayed');setTimeout(()=>{document.getElementById('r').textContent='Result: correct'},6000)">Check answer</button><p id="r"></p></main>`),
  '/navlab/selection-only': () =>
    page('Selection', `<style>.opt{cursor:pointer;padding:6px}.selected{outline:2px solid blue}</style><main><h1>Pick one</h1>
<div class="opt" id="a" onclick="document.querySelectorAll('.opt').forEach(o=>o.classList.remove('selected'));this.classList.add('selected')">Option A</div>
<div class="opt" id="b" onclick="document.querySelectorAll('.opt').forEach(o=>o.classList.remove('selected'));this.classList.add('selected')">Option B</div>
<label for="r3" class="choice"><div><div><span><bdi>Option C</bdi></span></div></div></label><input type="radio" id="r3" name="q" style="display:none"></main>`),
  '/navlab/late-control': () =>
    page('Late control', `<main><h1>Loading controls</h1><button id="b" style="display:none" onclick="hit('late-control')">Submit step</button><p id="status"></p></main><script>setTimeout(()=>{document.getElementById('b').style.display='inline-block'},1500)</script>`),
  '/navlab/editor-starter': () =>
    page('Editor starter', `<main><h1>Exercise</h1><label for="code">Code</label><textarea id="code" aria-label="Code editor" rows="4">print()</textarea></main>`),
  // A rich code editor (CodeMirror 6 shape): its hidden input sits under the rendered content layer.
  '/navlab/rich-editor': () => page('Rich editor', richEditor('')),
  '/navlab/rich-editor-filled': () => page('Rich editor', richEditor('old_program()')),
  // A control whose only effect is scrolling: text, url and element count stay the same.
  '/navlab/back-to-top': () =>
    page('Back to top', `<main><h1>Long lesson</h1><div style="height:3000px">content</div><button type="button" onclick="window.scrollTo(0,0)"><img alt="Top" src="data:image/gif;base64,R0lGODlhAQABAAAAACw=" width="40" height="40"></button></main>`),
  // Two fill-in-the-blank exercises, each with its own identically named Run button.
  '/navlab/two-blanks': () =>
    page('Two blanks', `<main>${[1, 2].map((n) => `<section><p>Exercise ${n}</p><pre class="ace_static_highlight"><div class="ace_line">if <input type="text" name="b${n}">:</div></pre>
<button onclick="hit('run-${n}:'+this.parentElement.querySelector('input').value)">Run code</button></section>`).join('')}</main>`),
  // Lesson key-points: hidden checkboxes ticked through their labels; the confirm button enables when all are ticked.
  '/navlab/key-points': () =>
    page('Key points', `<main><ul>${[1, 2].map((n) => `<li><label for="cb${n}"><span><input type="checkbox" id="cb${n}" name="summaryCheck${n}" style="position:absolute;width:0;height:0;opacity:0"><span>✓</span></span><span>Point ${n}</span></label></li>`).join('')}</ul>
<button id="ok" disabled onclick="hit('understood')">Understood</button><p id="status"></p></main>
<script>document.querySelectorAll('input[name^=summaryCheck]').forEach(i=>i.addEventListener('change',()=>{document.getElementById('ok').disabled=![...document.querySelectorAll('input[name^=summaryCheck]')].every(x=>x.checked)}))</script>`),
  // A lesson check question whose radio inputs are 0x0 and drawn through their labels.
  '/navlab/drawn-radios': () =>
    page('Drawn radios', `<main><h2>Question</h2><p>Which means both conditions hold?</p><ul>${['a and b', 'a or b'].map((t, i) => `<li><label for="q-${i}"><span><input type="radio" id="q-${i}" name="q-${t}" value="${i + 1}" style="position:absolute;width:0;height:0;opacity:0"><span class="dot"></span></span><span>${t}</span></label></li>`).join('')}</ul><button>Next</button></main>`),
  // Two lesson questions with identical option names: the first is answered (disabled), the second is open.
  '/navlab/two-questions': () =>
    page('Two questions', `<main>${[0, 1].map((q) => `<section><h2>Question</h2><ul>${['a and b', 'a or b'].map((t, i) => `<li><label for="q${q}-${i}"><span><input type="radio" id="q${q}-${i}" name="q${q}-${t}" ${q === 0 ? 'disabled' + (i === 0 ? ' checked' : '') : ''} style="position:absolute;width:0;height:0;opacity:0"><span class="dot"></span></span><span>${t}</span></label></li>`).join('')}</ul></section>`).join('')}</main>`),
  '/navlab/editor-noselectall': () =>
    page('No select-all', `<main><h1>Exercise</h1><pre id="code" contenteditable="true" aria-label="Code editor" style="min-height:60px;border:1px solid #999">old_program()</pre></main>
<script>document.getElementById('code').addEventListener('keydown',e=>{if((e.metaKey||e.ctrlKey)&&e.key.toLowerCase()==='a')e.preventDefault();});</script>`),
  '/navlab/editor-revert': () =>
    page('Reverting editor', `<main><h1>Exercise</h1><textarea id="code" aria-label="Code editor" rows="4">print()</textarea></main>
<script>const c=document.getElementById('code');c.addEventListener('input',()=>setTimeout(()=>{c.value='print()'},200));</script>`),
  '/navlab/rerender': () =>
    page('Re-render', `<main><h1>Re-rendering</h1><div id="w"></div><p id="status"></p></main><script>function r(){const w=document.getElementById('w');w.innerHTML='';const b=document.createElement('button');b.textContent='Save progress';b.onclick=()=>hit('rerender');w.appendChild(b);}r();setInterval(r,200);</script>`),
  '/navlab/bottom-button': () =>
    page('Bottom button', `<main style="height:960px;position:relative"><h1>Tall window</h1><button style="position:absolute;top:900px;left:20px" onclick="hit('bottom')">Answer</button></main>`, 'html,body{overflow:hidden}'),

  // the same lesson after a redesign: the control was renamed (a learned skill must notice and be invalidated)
  '/navlab/nested-v2': () =>
    page('Nested v2', `<header style="height:80px;background:#eee">App header</header>
<div id="panel" aria-label="Lesson panel" style="height:calc(100vh - 80px);overflow-y:auto"><main>${filler(30, 'Item')}<button onclick="hit('nested-v2')">Start exercise</button></main><p id="status"></p></div>`, 'html,body{height:100%;overflow:hidden}'),

  // a chapter end whose only way on is a graded test: advance must not take it
  '/navlab/test-gate': () => page('Chapter end', `<main><h1>Chapter 1 finished</h1>${filler(10)}<button onclick="hit('start-test')">Start test</button> <a href="/navlab/chapter/2" onclick="hit('exam-link')">Take the exam</a></main>`),
  '/navlab/chapter/2': () => page('Chapter 2', `<main><h1>Chapter 2</h1><p>Welcome to the next chapter.</p></main>`),
};
Object.assign(navPages, coursePages);
// a site redesign at the same address (layout-change lab)
const nestedOriginal = navPages['/navlab/nested'];
navPages['/navlab/nested'] = () => (navState.variant === 'nested-v2' ? navPages['/navlab/nested-v2']() : nestedOriginal());
