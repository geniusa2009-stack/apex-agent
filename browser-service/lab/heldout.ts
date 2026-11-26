// HELD-OUT benchmark site. Written after the autopilot heuristics were frozen for Phase 2.1; the autopilot code must
// not be changed in response to results on this site (results are reported as-is).
const board = {
  Backlog: [['Write docs', 'Lina', '2026-12-05'], ['Plan Q1', 'Karim', '2027-01-10']],
  'In progress': [['Migrate database', 'Lina', '2026-11-30'], ['Fix login bug', 'Yousef', '2026-11-28']],
  Done: [['Set up CI', 'Karim', '2026-10-01'], ['Design logo', 'Nour', '2026-09-15'], ['Hire QA', 'Yousef', '2026-10-20'], ['Kickoff', 'Lina', '2026-09-01']],
};

const shell = (title: string, body: string) =>
  `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${title} · TaskTrackr</title></head><body><header><strong>TaskTrackr</strong>
<div role="tablist" aria-label="Columns">${Object.keys(board).map((c) => `<a role="tab" href="/tracker/column/${encodeURIComponent(c)}">${c}</a>`).join(' ')}</div></header>${body}</body></html>`;

export const heldout: Record<string, (path: string) => string | undefined> = {
  tracker: (path) => {
    if (path === '/tracker') return shell('Board', `<main><h1>Team board</h1><p>${Object.values(board).flat().length} cards across ${Object.keys(board).length} columns. Pick a column above.</p></main>`);
    const col = decodeURIComponent(path.replace('/tracker/column/', ''));
    if (path.startsWith('/tracker/column/') && col in board) {
      const cards = board[col as keyof typeof board];
      return shell(col, `<main><h1>${col}</h1><p>${cards.length} cards</p><ul>${cards.map((c, i) => `<li><a href="/tracker/card/${encodeURIComponent(col)}/${i}">${c[0]}</a></li>`).join('')}</ul></main>`);
    }
    const m = /^\/tracker\/card\/([^/]+)\/(\d+)$/.exec(path);
    if (m) {
      const c = board[decodeURIComponent(m[1]) as keyof typeof board]?.[Number(m[2])];
      if (c) return shell(c[0], `<main><article><h1>${c[0]}</h1><p>Assignee: <span>${c[1]}</span></p><p>Due: <time>${c[2]}</time></p><p>Column: ${decodeURIComponent(m[1])}</p></article></main>`);
    }
    return undefined;
  },
};
