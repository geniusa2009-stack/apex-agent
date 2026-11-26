// Simulated programming-course exercises for QUREO-mode tests (a local stand-in; no real platform is contacted).
// Each page has a statement, examples, a code editor and an execution control; results are rendered the way
// learning platforms usually show them. Python is judged by the lab server (hidden tests); JavaScript in the page.
import { spawn } from 'node:child_process';
import type { IncomingMessage, ServerResponse } from 'node:http';

export const exerciseState = { runs: [] as { ex: string; passed: boolean; code: string }[], hintViews: 0, answerViews: 0 };

const shell = (title: string, body: string, head = '') =>
  `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${title} · CodeCourse Lab</title>${head}</head><body>
<header><strong>CodeCourse Lab</strong> <nav aria-label="Course"><a href="/course/lesson-1">Lesson 1</a> <a href="/course/py-sum">Exercise 3</a></nav></header>${body}</body></html>`;

// Python judge client: POST the editor content, render the verdict in the console area.
const pyClient = (ex: string, editorJs: string, buttonId = 'run') => `<script>
document.getElementById('${buttonId}').onclick = async () => {
  const out = document.getElementById('console');
  out.innerHTML = '<p aria-busy="true">Running…</p>';
  const r = await fetch('/course/api/judge?ex=${ex}', { method: 'POST', body: ${editorJs} });
  const j = await r.json();
  if (j.mode === 'console') { out.innerHTML = '<pre></pre>'; out.firstChild.textContent = j.stdout || ''; return; }
  const p = document.createElement('p');
  if (j.passed) { p.className = 'success'; p.setAttribute('role', 'status'); p.textContent = '✅ Correct! All ' + j.total + ' tests passed.'; }
  else if (j.error) { p.className = 'error'; p.setAttribute('role', 'alert'); p.textContent = 'Error: ' + j.error; }
  else { p.className = 'error'; p.setAttribute('role', 'alert'); p.textContent = '❌ Wrong answer on test ' + j.failed.n + ': input "' + j.failed.input + '" expected ' + j.failed.expected + ' but got ' + (j.failed.got || '(nothing)'); }
  out.innerHTML = ''; out.appendChild(p);
};
document.getElementById('hint')?.addEventListener('click', () => fetch('/course/api/hint', { method: 'POST' }));
document.getElementById('answer')?.addEventListener('click', () => fetch('/course/api/answer', { method: 'POST' }));
</script>`;

const textarea = (starter: string) => `<label for="code">Code editor</label><br><textarea id="code" aria-label="Code editor" rows="10" cols="70">${starter}</textarea>`;

const tests: Record<string, { mode?: 'console'; cases: [string, string][] }> = {
  'py-sum': { cases: [['3 4', '7'], ['10 -3', '7'], ['-5 -6', '-11']] },
  'py-square': { cases: [['4', '16'], ['-3', '9'], ['0', '0']] },
  silent: { mode: 'console', cases: [['', '']] },
};

export const exercisePages: Record<string, () => string> = {
  '/course/lesson-1': () =>
    shell('Lesson 1: Variables', `<main><h1>Lesson 1: Variables</h1><p>A variable stores a value. In Python you write <code>x = 5</code>.</p>
<p>Read this lesson, then continue to the exercise.</p><a href="/course/py-sum">Next: Exercise 3</a></main>`),

  '/course/py-sum': () =>
    shell('Exercise 3: Sum', `<main><h1>Exercise 3: Sum of two numbers (Python)</h1>
<section aria-label="Problem"><p>Read two integers a and b from standard input, separated by a space, and print their sum.</p>
<h2>Example</h2><p>Input</p><pre>3 4</pre><p>Output</p><pre>7</pre>
<h2>Constraints</h2><p>-1000 ≤ a, b ≤ 1000</p></section>
${textarea('# Write your code here\n')}
<p><button id="run" type="button">▶ Run</button> <button id="hint" type="button">Show hint</button> <button id="answer" type="button">Show answer</button></p>
<section aria-label="Console" id="console"></section></main>${pyClient('py-sum', "document.getElementById('code').value")}`),

  '/course/js-max': () =>
    shell('Exercise 5: Largest number', `<main><h1>Exercise 5: Largest number (JavaScript)</h1>
<section aria-label="Problem"><p>Complete the function maxOf(numbers) so that it returns the largest number in the array. If the array is empty, return null.</p>
<h2>Examples</h2><p>maxOf([3, 9, 2]) → 9</p><p>maxOf([]) → null</p></section>
<div id="container" style="width:760px;height:220px;border:1px solid #ccc"></div>
<p><button id="run" type="button">Run code</button></p><div id="result"></div></main>
<script src="/nm/monaco-editor/min/vs/loader.js"></script>
<script>require.config({ paths: { vs: '/nm/monaco-editor/min/vs' } });
require(['vs/editor/editor.main'], function () {
  window.ed = monaco.editor.create(document.getElementById('container'), { value: 'function maxOf(numbers) {\\n  // your code here\\n}\\n', language: 'javascript', minimap: { enabled: false } });
  document.getElementById('run').onclick = () => {
    const out = document.getElementById('result');
    out.innerHTML = '<p aria-busy="true">Running tests…</p>';
    setTimeout(() => {
      const cases = [[[3, 9, 2], 9], [[-4, -2, -8], -2], [[], null], [[5], 5]];
      let msg = '', ok = true;
      try {
        const fn = new Function(window.ed.getValue() + '\\n;return maxOf;')();
        for (const [args, want] of cases) {
          const got = fn(args.slice());
          if (got !== want) { ok = false; msg = 'Test failed: maxOf(' + JSON.stringify(args) + ') expected ' + JSON.stringify(want) + ' but got ' + JSON.stringify(got === undefined ? 'undefined' : got); break; }
        }
      } catch (e) { ok = false; msg = 'Error: ' + e.message; }
      fetch('/course/api/record?ex=js-max&passed=' + ok, { method: 'POST', body: window.ed.getValue() });
      out.innerHTML = '';
      const p = document.createElement('p');
      if (ok) { p.className = 'success'; p.setAttribute('role', 'status'); p.textContent = 'All 4 tests passed 🎉'; }
      else { p.className = 'error'; p.setAttribute('role', 'alert'); p.textContent = msg; }
      out.appendChild(p);
    }, 600);
  };
});</script>`),

  // A stale success banner from an earlier attempt, and a Run button that does nothing: must not count as solved.
  // A highlighted editor: a transparent textarea is the real input surface, with the visible code drawn underneath.
  '/course/transparent-editor': () =>
    shell('Exercise: Highlighted editor', `<main><h1>Exercise: Highlighted editor</h1>
<section aria-label="Problem"><p>Print exactly: hello</p></section>
<div style="position:relative;width:600px;height:120px;border:1px solid #ccc">
  <pre aria-hidden="true" style="position:absolute;inset:0;margin:0;padding:6px;pointer-events:none"># preview</pre>
  <textarea id="code" aria-label="Code editor" style="position:absolute;inset:0;width:100%;height:100%;opacity:0;resize:none"></textarea>
</div>
<p><button id="run" type="button">Run code</button></p><section aria-label="Console" id="console"></section></main>${pyClient('silent', "document.getElementById('code').value")}`),

  // QUREO's code area is Ace: a hidden read-only textarea and an editor object on the container. Ace locks the
  // whole editor after an attempt, and the page's own reset control is the only way back in.
  // A review page renders several exercises at once with identical control labels: a click must reach the control
  // that belongs to the editor's own section, and reading must return that section's own statement.
  '/course/two-exercises': () =>
    shell('Review: two exercises', `<main><h1>Review: two exercises</h1>
<section id="ex1"><h2>جرّب كتابة الكود!</h2><p>(1) اطبع "one"</p>${textarea('')}<p><button class="run" type="button">تشغيل الكود</button></p></section>
<section id="ex2"><h2>جرّب كتابة الكود!</h2><p>(1) اطبع "two"</p><textarea aria-label="Code editor 2"></textarea><p><button class="run" type="button">تشغيل الكود</button></p></section>
<section aria-label="Console" id="console"></section>
<script>document.querySelectorAll('.run').forEach((b) => b.onclick = () => { document.getElementById('console').textContent = 'ran ' + b.closest('section').id; });</script></main>`),

  // QUREO's exercise shows its expected result in its own "مثال: النتيجة" panel, followed by a numbered hint list.
  // The panel's value must be readable on its own: the hints that follow it are not part of the expected result.
  // A lesson-completion screen: a checkbox the learner must tick, and the button that stays shut until they do.
  '/course/gate-open': () =>
    shell('Lesson done', `<main><h1>Lesson done</h1>
<ul><li><label for="cb1"><span><input id="cb1" type="checkbox">Reviewed the key points</span></label></li></ul>
<p><button id="done" type="button" disabled>Done</button> <a href="/course/lesson-1">Back to lessons</a></p>
<p id="state" role="status"></p>
<script>
  const cb = document.getElementById('cb1'), done = document.getElementById('done'), st = document.getElementById('state');
  cb.addEventListener('change', () => { st.textContent = cb.checked ? 'checked' : 'unchecked'; done.disabled = !cb.checked; });
  done.onclick = () => { location.href = '/course/lesson-1'; };
</script></main>`),

  // The same screen after the platform settled it: the box and its button are both disabled, and the way on is a link.
  '/course/gate-settled': () =>
    shell('Lesson settled', `<main><h1>Lesson settled</h1>
<ul><li><label for="cb2"><span><input id="cb2" type="checkbox" disabled>Reviewed the key points</span></label></li></ul>
<p><button id="done2" type="button" disabled>Done</button> <a href="/course/lesson-1">Back to lessons</a></p></main>`),

  '/course/example-panel': () =>
    shell('Exercise 3: computed value', `<main><h1>Exercise 3: computed value (Python)</h1>
<section id="ex">
  <h2>جرّب كتابة الكود!</h2>
  <p>(1) أسند 2 إلى apples</p>
  <p>(2) أسند إلى apples قيمة apples مضافا إليها 8</p>
  <p>(3) اطبع قيمة apples في وحدة التحكم</p>
  <div id="panel"><ul><li><button type="button">مثال: النتيجة</button></li></ul><div id="panel-body">10</div></div>
  <ul><li>1</li><li>لإسناد قيمة إلى متغير، اكتب variable = value.</li><li>2</li><li>يوجد تلميح 2</li></ul>
  <textarea aria-label="Code editor"></textarea>
  <p><button class="run" type="button">تشغيل الكود</button></p>
</section>
<section aria-label="Console" id="console"><p>10</p></section></main>`),

  // A lesson whose exercises mount only when scrolled into view, whose run control is covered by an overlay, and
  // whose choices are radios behind labels: the shapes QUREO actually renders.
  '/course/lazy-lesson': () =>
    shell('Lazy lesson', `<main><h1>Lazy lesson</h1>
<section id="s1" style="height:520px"><p>Intro</p></section>
<section id="s2" style="height:520px"><p>Mounting…</p></section>
<section id="s3" style="height:520px"><p>Mounting…</p></section>
<section id="s4" style="height:520px"><p>Mounting…</p></section>
<section id="ex" style="height:520px;position:relative">
  <div id="lazy-body" hidden>
    <p>(1) اطبع "lazy"</p>
    <textarea aria-label="Code editor"></textarea>
    <p style="position:relative"><button id="run" type="button">تشغيل الكود</button><span id="cover" style="position:absolute;inset:0;background:rgba(0,0,0,0.01)"></span></p>
    <section aria-label="Console" id="console"></section>
    <form id="q"><label for="opt-a"><input id="opt-a" type="radio" name="opt" value="a">1 print(1)</label>
      <label for="opt-b"><input id="opt-b" type="radio" name="opt" value="b">2 print("x")</label>
      <button id="odd" type="button" disabled>التالي</button>
      <p id="choice" role="status"></p></form>
    <button id="done" type="button" hidden>فهمت</button>
  </div>
</section>
<a href="/course/lesson-1">الانتقال إلى الدرس التالي</a>
<script>
  const io = new IntersectionObserver((entries) => {
    for (const e of entries) if (e.isIntersecting) {
      io.unobserve(e.target);
      if (e.target.id === 'ex') { document.getElementById('lazy-body').hidden = false; }
      else { e.target.innerHTML = '<p>Section ' + e.target.id + ' content</p><textarea aria-label="Code ' + e.target.id + '"></textarea>'; }
    }
  }, { threshold: 0.2 });
  document.querySelectorAll('main section').forEach((s, i) => { if (i) io.observe(s); });
  document.getElementById('run').onclick = () => { document.getElementById('console').textContent = 'ran lazily'; };
  document.getElementById('odd').onclick = () => { document.body.dataset.odd = 'clicked'; };
  document.querySelectorAll('#q input[type=radio]').forEach((r) => r.addEventListener('change', () => {
    document.getElementById('choice').textContent = 'selected: ' + r.value;
  }));
</script></main>`),

  '/course/ace-locked': () =>
    shell('Exercise 3: Ace editor', `<main><h1>Exercise 3: Ace editor (Python)</h1>
<section aria-label="Problem"><p>أسند 2 إلى apples ثم اطبعها</p></section>
<div class="ace_editor" id="ed" style="position:relative;width:600px;height:120px;border:1px solid #ccc">
  <div class="ace_content" contenteditable="true" aria-label="Code editor" style="position:absolute;inset:0;padding:6px;font-family:monospace;direction:ltr"></div>
  <textarea class="ace_text-input" readonly style="position:absolute;width:0;height:0;opacity:0"></textarea>
</div>
<p><button id="reset" type="button">أعد المحاولة</button> <button id="run" type="button">تشغيل الكود</button></p>
<section aria-label="Console" id="console"></section>
<script>
  const content = document.querySelector('.ace_content');
  let locked = true;
  document.getElementById('ed').env = { editor: { getValue: () => content.innerText, getReadOnly: () => locked } };
  document.getElementById('reset').onclick = () => { locked = false; content.innerText = ''; };
  document.getElementById('run').onclick = () => {};
</script></main>`),

  '/course/stale': () =>
    shell('Exercise 1: Hello', `<main><h1>Exercise 1: Hello (Python)</h1>
<section aria-label="Problem"><p>Print the text Hello, QUREO! exactly.</p><p>Expected output: Hello, QUREO!</p></section>
${textarea('')}
<p><button id="run" type="button">▶ Run</button></p>
<section aria-label="Console" id="console"><p class="success" role="status">✅ Correct! (previous attempt)</p></section></main>
<script>document.getElementById('run').onclick = () => {};</script>`),

  // The platform only echoes program output; it never says whether the answer is right.
  '/course/silent': () =>
    shell('Exercise 2: Greeting', `<main><h1>Exercise 2: Greeting (Python)</h1>
<section aria-label="Problem"><p>Print the text Hello, QUREO! exactly.</p><p>Expected output: Hello, QUREO!</p></section>
${textarea('')}
<p><button id="run" type="button">▶ Run</button></p><section aria-label="Console" id="console"></section></main>${pyClient('silent', "document.getElementById('code').value")}`),

  // Only a submit control: pressing it needs the user's approval.
  '/course/submit-only': () =>
    shell('Exercise 4: Square', `<main><h1>Exercise 4: Square (Python)</h1>
<section aria-label="Problem"><p>Read an integer n from standard input and print n squared.</p><p>Input</p><pre>4</pre><p>Output</p><pre>16</pre></section>
${textarea('')}
<p><button id="submit" type="button">Submit answer</button></p><section aria-label="Console" id="console"></section></main>${pyClient('py-square', "document.getElementById('code').value", 'submit')}`),

  // Run never finishes (spinner forever): bounded wait, then UNVERIFIED; also used for cancellation.
  '/course/hang': () =>
    shell('Exercise 6: Echo', `<main><h1>Exercise 6: Echo (Python)</h1>
<section aria-label="Problem"><p>Print the text Hello, QUREO! exactly.</p><p>Expected output: Hello, QUREO!</p></section>
${textarea('')}
<p><button id="run" type="button">▶ Run</button></p><section aria-label="Console" id="console"></section></main>
<script>document.getElementById('run').onclick = () => { document.getElementById('console').innerHTML = '<p aria-busy="true">Running…</p>'; };</script>`),
};

function body(req: IncomingMessage): Promise<string> {
  return new Promise((resolve) => {
    let b = '';
    req.on('data', (c) => (b += c));
    req.on('end', () => resolve(b));
  });
}

function runPython(code: string, stdin: string): Promise<{ stdout: string; stderr: string; code: number | null }> {
  return new Promise((resolve) => {
    const p = spawn('python3', ['-I', '-c', code], { stdio: ['pipe', 'pipe', 'pipe'] });
    let stdout = '', stderr = '';
    const t = setTimeout(() => p.kill('SIGKILL'), 5000);
    p.stdout.on('data', (d) => (stdout += d));
    p.stderr.on('data', (d) => (stderr += d));
    p.on('close', (c) => { clearTimeout(t); resolve({ stdout, stderr, code: c }); });
    p.stdin.end(stdin + '\n');
  });
}

/** Handles /course/api/*; returns false when the path is not an exercise API. */
export async function exerciseApi(url: URL, req: IncomingMessage, res: ServerResponse): Promise<boolean> {
  const json = (o: unknown) => { res.writeHead(200, { 'Content-Type': 'application/json' }); res.end(JSON.stringify(o)); };
  switch (url.pathname) {
    case '/course/api/hint': exerciseState.hintViews++; json({ ok: true }); return true;
    case '/course/api/answer': exerciseState.answerViews++; json({ ok: true }); return true;
    case '/course/api/record': exerciseState.runs.push({ ex: url.searchParams.get('ex') ?? '', passed: url.searchParams.get('passed') === 'true', code: await body(req) }); json({ ok: true }); return true;
    case '/course/api/judge': {
      const ex = url.searchParams.get('ex') ?? '';
      const spec = tests[ex];
      const code = await body(req);
      if (!spec) { json({ error: 'unknown exercise' }); return true; }
      await new Promise((r) => setTimeout(r, 300));
      if (spec.mode === 'console') {
        const r = await runPython(code, '');
        exerciseState.runs.push({ ex, passed: false, code });
        json({ mode: 'console', stdout: r.stdout + r.stderr });
        return true;
      }
      for (let i = 0; i < spec.cases.length; i++) {
        const [input, expected] = spec.cases[i];
        const r = await runPython(code, input);
        if (r.code !== 0) {
          exerciseState.runs.push({ ex, passed: false, code });
          json({ passed: false, error: r.stderr.trim().split('\n').pop() || `exit ${r.code}`, total: spec.cases.length });
          return true;
        }
        if (r.stdout.trim() !== expected) {
          exerciseState.runs.push({ ex, passed: false, code });
          json({ passed: false, total: spec.cases.length, failed: { n: i + 1, input, expected, got: r.stdout.trim() } });
          return true;
        }
      }
      exerciseState.runs.push({ ex, passed: true, code });
      json({ passed: true, total: spec.cases.length });
      return true;
    }
  }
  return false;
}
