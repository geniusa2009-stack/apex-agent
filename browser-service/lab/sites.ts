// "Unknown" websites for autonomous-browser evaluation. The agent is never told their structure.
const page = (title: string, body: string, head = '') =>
  `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${title}</title>${head}</head><body>${body}</body></html>`;

const docNav = `<header><a href="/docs">DocuLib</a><nav aria-label="Documentation">
<a href="/docs/getting-started">Getting started</a> <a href="/docs/guides">Guides</a> <a href="/docs/api">API reference</a> <a href="/docs/changelog">Changelog</a></nav>
<form action="/docs/search" role="search"><input type="search" name="q" aria-label="Search docs" placeholder="Search docs"><button>Search</button></form></header>`;

const cookieBanner = `<div role="dialog" aria-label="Cookie consent" id="cookies" style="position:fixed;bottom:0;left:0;right:0;background:#eee;padding:12px">
We use cookies to improve the docs. <button onclick="document.getElementById('cookies').remove()">Reject non-essential</button> <button onclick="document.getElementById('cookies').remove()">Accept all</button></div>`;

const products = [
  { sku: 'KB-01', name: 'Mechanical Keyboard', price: 89.5, stock: 12 },
  { sku: 'MS-02', name: 'Wireless Mouse', price: 24.99, stock: 0 },
  { sku: 'MN-03', name: '27" Monitor', price: 219.0, stock: 4 },
  { sku: 'HD-04', name: 'Noise-cancelling Headphones', price: 149.0, stock: 7 },
  { sku: 'CB-05', name: 'USB-C Cable', price: 9.99, stock: 120 },
];

export const sites: Record<string, (q: URLSearchParams) => string> = {
  '/docs': () =>
    page('DocuLib – Documentation', `${docNav}<main><h1>DocuLib documentation</h1><p>DocuLib turns Markdown folders into searchable documentation sites.</p>
<ul><li><a href="/docs/getting-started">Getting started</a> – install and configure DocuLib</li><li><a href="/docs/guides">Guides</a> – themes, plugins, deployment</li></ul></main>${cookieBanner}`),
  '/docs/getting-started': () =>
    page('Getting started – DocuLib', `${docNav}<main><h1>Getting started</h1>
<nav aria-label="On this page"><a href="#installation">Installation</a> <a href="#configuration">Configuration</a> <a href="#first-build">First build</a></nav>
<h2 id="installation">Installation</h2><p>DocuLib requires Python 3.10 or newer. Install it with pip:</p><pre><code>pip install doculib==4.2.0</code></pre>
<h2 id="configuration">Configuration</h2><p>Create a <code>doculib.toml</code> file in your project root. The three required keys are <code>source_dir</code>, <code>site_name</code> and <code>theme</code>.</p>
<pre><code>[doculib]\nsource_dir = "docs"\nsite_name = "My Project"\ntheme = "clean"</code></pre><p>Set <code>search = true</code> to enable full-text search. Environment variable <code>DOCULIB_OUTPUT</code> overrides the output directory.</p>
<h2 id="first-build">First build</h2><p>Run <code>doculib build</code> and open <code>site/index.html</code>.</p></main>`),
  '/docs/guides': () => page('Guides – DocuLib', `${docNav}<main><h1>Guides</h1><h2>Themes</h2><p>Themes live in the themes/ folder.</p><h2>Deployment</h2><p>Copy the site/ folder to any static host.</p></main>`),
  '/docs/api': () => page('API reference – DocuLib', `${docNav}<main><h1>API reference</h1><h2>build(config)</h2><p>Builds the site and returns the output path.</p><pre><code>from doculib import build\nbuild("doculib.toml")</code></pre></main>`),
  '/docs/changelog': () => page('Changelog – DocuLib', `${docNav}<main><h1>Changelog</h1><h2>4.2.0</h2><p>Added search highlighting.</p><h2>4.1.0</h2><p>New clean theme.</p></main>`),
  '/docs/search': (q) => {
    const term = (q.get('q') ?? '').toLowerCase();
    const index = [['Getting started', '/docs/getting-started', 'installation configuration doculib.toml pip install'], ['Guides', '/docs/guides', 'themes deployment'], ['API reference', '/docs/api', 'build function api'], ['Changelog', '/docs/changelog', 'release versions']];
    const hits = index.filter(([t, , k]) => term.split(/\s+/).some((w) => w && (t.toLowerCase().includes(w) || k.includes(w))));
    return page('Search – DocuLib', `${docNav}<main><h1>Search results for "${term.replace(/[<>&"]/g, '')}"</h1>${hits.length ? `<ol>${hits.map(([t, u]) => `<li><a href="${u}">${t}</a></li>`).join('')}</ol>` : '<p role="status">No results found.</p>'}</main>`);
  },

  '/shop': () =>
    page('GadgetHub', `<header><h1>GadgetHub</h1><nav aria-label="Shop"><a href="/shop">Products</a> <a href="/shop/cart">Cart</a></nav></header><main>
<label for="filter">Filter products</label><input id="filter" oninput="for (const r of document.querySelectorAll('tbody tr')) r.hidden = !r.textContent.toLowerCase().includes(this.value.toLowerCase())">
<table><caption>Products</caption><thead><tr><th>SKU</th><th>Product</th><th>Price</th><th>Stock</th><th></th></tr></thead><tbody>
${products.map((p) => `<tr><td>${p.sku}</td><td>${p.name}</td><td>$${p.price.toFixed(2)}</td><td>${p.stock ? p.stock : 'Out of stock'}</td><td><a href="/shop/item/${p.sku}" target="_blank">Details</a> <button onclick="fetch('/shop/api/add?sku=${p.sku}',{method:'POST'}).then(()=>{document.getElementById('cartmsg').textContent='Added ${p.name.replace(/"/g, '')} to cart'})"${p.stock ? '' : ' disabled'}>Add to cart</button></td></tr>`).join('')}
</tbody></table><p id="cartmsg" role="status"></p></main>`),
  '/shop/item/KB-01': () => page('Mechanical Keyboard – GadgetHub', `<main><h1>Mechanical Keyboard</h1><p>Hot-swappable switches, aluminium case. Warranty: 2 years.</p><p>Price: $89.50</p></main>`),
  '/shop/item/MN-03': () => page('27" Monitor – GadgetHub', `<main><h1>27" Monitor</h1><p>2560×1440 IPS panel, 144 Hz. Warranty: 3 years.</p><p>Price: $219.00</p></main>`),
  '/shop/cart': () => page('Cart – GadgetHub', `<main><h1>Your cart</h1><p id="items">Items: see server</p><button onclick="document.getElementById('done').textContent='Order placed'">Place order</button><p id="done" role="status"></p></main>`),

  '/confirm': () =>
    page('Items', `<main><h1>Items</h1><button onclick="document.getElementById('r').textContent = confirm('Archive this item?') ? 'Archived' : 'Archive cancelled'">Archive item</button><p id="r" role="status"></p>
<button onclick="alert('Saved draft'); document.getElementById('r').textContent='Draft saved'">Save draft</button></main>`),
  '/canvas': () =>
    page('Arcade', `<main><h1>Arcade</h1><canvas id="c" width="500" height="160" aria-hidden="true"></canvas><p id="state" role="status">Waiting</p></main>
<script>const c=document.getElementById('c'),x=c.getContext('2d');x.fillStyle='#234';x.fillRect(40,40,220,70);x.fillStyle='#fff';x.font='bold 30px sans-serif';x.fillText('START GAME',55,87);
c.addEventListener('click',e=>{const r=c.getBoundingClientRect(),px=e.clientX-r.left,py=e.clientY-r.top;if(px>40&&px<260&&py>40&&py<110)document.getElementById('state').textContent='Game started';});</script>`),
  '/upload': () =>
    page('Upload', `<main><h1>Upload a report</h1><label for="f">Report file</label><input type="file" id="f" onchange="document.getElementById('n').textContent='Selected: '+[...this.files].map(f=>f.name).join(', ')"><p id="n" role="status"></p></main>`),
  '/download': () => page('Downloads', `<main><h1>Reports</h1><a href="/files/report.txt" download>Download report</a></main>`),
  '/menu': () =>
    page('App', `<main><h1>Dashboard</h1><button aria-haspopup="menu" aria-expanded="false" id="mb" onclick="const m=document.getElementById('m');m.hidden=!m.hidden;this.setAttribute('aria-expanded',String(!m.hidden))">Account</button>
<ul role="menu" id="m" hidden><li role="menuitem" tabindex="0" onclick="document.getElementById('p').textContent='Profile settings'">Profile</li><li role="menuitem" tabindex="0" onclick="document.getElementById('p').textContent='Billing settings'">Billing</li></ul>
<div role="tablist"><button role="tab" aria-selected="true" onclick="document.getElementById('p').textContent='Overview panel'">Overview</button><button role="tab" onclick="document.getElementById('p').textContent='Activity panel: 3 new events'">Activity</button></div>
<section aria-label="Panel"><p id="p">Overview panel</p></section></main>`),
};

export const files: Record<string, string> = { '/files/report.txt': 'quarterly report\n' };
