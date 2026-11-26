// Phase-2.1 benchmark sites. State that tasks may change is kept in `labState2` so outcomes can be verified.
export const labState2 = { theme: 'light', flakyHits: 0, wizard: {} as Record<string, string> };

const page = (title: string, body: string, opts: { lang?: string; dir?: string; head?: string } = {}) =>
  `<!doctype html><html lang="${opts.lang ?? 'en'}" dir="${opts.dir ?? 'ltr'}"><head><meta charset="utf-8"><title>${title}</title>${opts.head ?? ''}</head><body>${body}</body></html>`;

const invoices = [
  ['INV-1039', '2026-08-01', '1,200.00', 'مدفوعة'],
  ['INV-1040', '2026-09-01', '860.50', 'مدفوعة'],
  ['INV-1041', '2026-10-01', '975.00', 'مدفوعة'],
  ['INV-1042', '2026-11-01', '1,310.25', 'متأخرة'],
];
const users = [
  [3, 'Sara Ali', 'sara@example.com', 'Admin'],
  [7, 'أحمد حسن', 'ahmed@example.com', 'Viewer'],
  [9, 'Mona Adel', 'mona@example.com', 'Editor'],
  [12, 'Omar Samy', 'omar@example.com', 'Viewer'],
];
const catalog = [
  ['AL-100', 'Alpha Lamp', '19.00'], ['BX-110', 'Box Fan', '35.00'], ['CC-120', 'Cable Clip', '3.50'], ['DK-130', 'Desk Mat', '24.00'],
  ['EB-140', 'Ear Buds', '59.00'], ['FL-150', 'Flash Light', '12.00'], ['GS-160', 'Gear Stand', '28.00'], ['HB-170', 'Hub Bridge', '45.00'],
  ['IK-180', 'Ink Kit', '15.00'], ['JR-190', 'Jar Rack', '22.00'], ['KM-200', 'Key Mat', '9.00'], ['QW-300', 'Quantum Widget', '42.00'],
];

const portalNav = `<nav aria-label="القائمة الرئيسية"><a href="/portal">الرئيسية</a> <a href="/portal/invoices">الفواتير</a> <a href="/portal/profile">الملف الشخصي</a></nav>`;
const docs2Nav = `<nav aria-label="Docs"><a href="/docs2">Overview</a> <a href="/docs2/configuration">Configuration</a> <a href="/docs2/deploy">Deploy</a></nav>`;

export const sites2: Record<string, (q: URLSearchParams) => string> = {
  '/portal': () => page('بوابة العملاء', `${portalNav}<main><h1>مرحباً بك</h1><p>من هنا تقدر تتابع فواتيرك وحسابك.</p></main>`, { lang: 'ar', dir: 'rtl' }),
  '/portal/invoices': () =>
    page('الفواتير', `${portalNav}<main><h1>الفواتير</h1><table><caption>كل الفواتير</caption><thead><tr><th>رقم الفاتورة</th><th>التاريخ</th><th>المبلغ</th><th>الحالة</th></tr></thead><tbody>
${invoices.map((r) => `<tr><td>${r[0]}</td><td>${r[1]}</td><td>${r[2]} EGP</td><td>${r[3]}</td></tr>`).join('')}</tbody></table></main>`, { lang: 'ar', dir: 'rtl' }),
  '/portal/profile': () => page('الملف الشخصي', `${portalNav}<main><h1>الملف الشخصي</h1><p>العميل: شركة النيل</p></main>`, { lang: 'ar', dir: 'rtl' }),

  '/admin/users': () =>
    page('Users – Admin', `<main><h1>Users</h1><label for="q">Search users</label><input id="q" type="search" oninput="for (const r of document.querySelectorAll('tbody tr')) r.hidden = !r.textContent.toLowerCase().includes(this.value.toLowerCase())">
<table><thead><tr><th>ID</th><th>Name</th><th>Role</th><th></th></tr></thead><tbody>
${users.map((u) => `<tr><td>${u[0]}</td><td>${u[1]}</td><td>${u[3]}</td><td><a href="/admin/users/${u[0]}">Details</a></td></tr>`).join('')}</tbody></table></main>`),
  ...Object.fromEntries(users.map((u) => [`/admin/users/${u[0]}`, () => page(`${u[1]} – Admin`, `<main><h1>${u[1]}</h1><dl><dt>Email</dt><dd>${u[2]}</dd><dt>Role</dt><dd>${u[3]}</dd><dt>User ID</dt><dd>${u[0]}</dd></dl><a href="/admin/users">Back to users</a></main>`)])),

  '/settings': () =>
    page('Settings', `<main><h1>Settings</h1><section aria-label="Appearance"><h2>Appearance</h2><label for="theme">Theme</label><select id="theme"><option ${labState2.theme === 'light' ? 'selected' : ''}>Light</option><option ${labState2.theme === 'dark' ? 'selected' : ''}>Dark</option></select>
<button onclick="fetch('/settings/api?theme='+document.getElementById('theme').value.toLowerCase(),{method:'POST'}).then(r=>r.json()).then(j=>{document.getElementById('st').textContent='Theme saved: '+j.theme;document.body.className=j.theme})">Save appearance</button>
<p id="st" role="status">Current theme: ${labState2.theme}</p></section></main>`),

  '/docs2': () => page('Orbit SDK – Docs', `${docs2Nav}<main><h1>Orbit SDK</h1><p>Orbit SDK connects services to the Orbit message bus.</p><p>See <a href="/docs2/configuration">Configuration</a> to set it up.</p></main>`),
  '/docs2/configuration': () =>
    page('Configuration – Orbit SDK', `${docs2Nav}<main><h1>Configuration</h1><p>Orbit SDK reads its settings from configuration files and the environment.</p>
<h2>Config file</h2><p>Optional <code>orbit.yaml</code> in the working directory.</p>
<h2>Environment variables</h2><p>The following environment variables configure the SDK:</p>
<table><thead><tr><th>Variable</th><th>Required</th><th>Default</th><th>Description</th></tr></thead><tbody>
<tr><td>ORBIT_URL</td><td>yes</td><td>—</td><td>Address of the Orbit bus</td></tr>
<tr><td>ORBIT_TOKEN</td><td>yes</td><td>—</td><td>Access token</td></tr>
<tr><td>ORBIT_LOG_LEVEL</td><td>no</td><td>info</td><td>Log verbosity</td></tr>
<tr><td>ORBIT_TIMEOUT</td><td>no</td><td>30s</td><td>Request timeout</td></tr></tbody></table>
<h2>Precedence</h2><p>Environment variables override the config file.</p></main>`),
  '/docs2/deploy': () => page('Deploy – Orbit SDK', `${docs2Nav}<main><h1>Deploy</h1><p>Build a container image and set the required environment variables in your platform.</p></main>`),

  '/catalog': (q) => {
    const p = Math.min(Math.max(Number(q.get('page') ?? '1') || 1, 1), 3);
    const items = catalog.slice((p - 1) * 4, p * 4);
    return page(`Catalog – page ${p}`, `<main><h1>Catalog</h1><table><thead><tr><th>SKU</th><th>Item</th><th>Price</th></tr></thead><tbody>
${items.map((i) => `<tr><td>${i[0]}</td><td>${i[1]}</td><td>$${i[2]}</td></tr>`).join('')}</tbody></table>
<nav aria-label="Pagination">${p > 1 ? `<a href="/catalog?page=${p - 1}">Previous page</a>` : ''} <span>Page ${p} of 3</span> ${p < 3 ? `<a href="/catalog?page=${p + 1}">Next page</a>` : ''}</nav></main>`);
  },

  '/wizard': (q) => {
    const step = q.get('step') ?? '1';
    if (step === '1')
      return page('Onboarding – step 1', `<main><h1>Onboarding: your name</h1><form action="/wizard"><input type="hidden" name="step" value="2"><label for="name">Your name</label><input id="name" name="name" required><button>Next</button></form></main>`);
    if (step === '2')
      return page('Onboarding – step 2', `<main><h1>Onboarding: choose a plan</h1><form action="/wizard"><input type="hidden" name="step" value="3"><input type="hidden" name="name" value="${(q.get('name') ?? '').replace(/[<>"&]/g, '')}"><label for="plan">Plan</label><select id="plan" name="plan"><option>Free</option><option>Pro</option><option>Team</option></select><button>Next</button></form></main>`);
    labState2.wizard = { name: q.get('name') ?? '', plan: q.get('plan') ?? '' };
    return page('Onboarding – summary', `<main><h1>Summary</h1><p role="status">Account for ${labState2.wizard.name.replace(/[<>"&]/g, '')} on the ${labState2.wizard.plan.replace(/[<>"&]/g, '')} plan is ready.</p></main>`);
  },

  '/report': () =>
    page('Reports', `<main><h1>Monthly report</h1><div id="slot" aria-busy="true">Preparing…</div></main>
<script>setTimeout(()=>{const s=document.getElementById('slot');s.removeAttribute('aria-busy');s.innerHTML='<button>Generate report</button>';s.querySelector('button').onclick=()=>{s.innerHTML='<p role="status">Revenue: 1,234 USD · Orders: 87</p>'};},1500);</script>`),

  '/status': () => {
    labState2.flakyHits++;
    if (labState2.flakyHits % 2 === 1)
      return page('Error', `<main><h1>Something went wrong</h1><p role="alert">Server error (502). Please try again.</p><a href="/status">Try again</a></main>`);
    return page('Service status', `<main><h1>Service status</h1><p role="status">All systems operational</p><p>Last incident: 2026-10-12</p></main>`);
  },
};

export const siteApis2: Record<string, (q: URLSearchParams) => Record<string, unknown>> = {
  '/settings/api': (q) => {
    const t = q.get('theme');
    if (t === 'dark' || t === 'light') labState2.theme = t;
    return { theme: labState2.theme };
  },
};
