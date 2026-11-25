// Minimal, safe Markdown renderer: builds React nodes (never injects raw HTML).
import type { ReactNode } from 'react';

const INLINE = /(\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\((?:https?:\/\/)[^)\s]+\)|_[^_]+_)/g;

function inline(text: string, key: string): ReactNode[] {
  const out: ReactNode[] = [];
  text.split(INLINE).forEach((part, i) => {
    const k = `${key}-${i}`;
    if (!part) return;
    if (part.startsWith('**') && part.endsWith('**')) out.push(<strong key={k}>{part.slice(2, -2)}</strong>);
    else if (part.startsWith('`') && part.endsWith('`')) out.push(<code key={k}>{part.slice(1, -1)}</code>);
    else if (part.startsWith('_') && part.endsWith('_') && part.length > 2) out.push(<em key={k}>{part.slice(1, -1)}</em>);
    else if (part.startsWith('[')) {
      const m = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(part);
      if (m) out.push(<a key={k} href={m[2]} target="_blank" rel="noreferrer noopener">{m[1]}</a>);
      else out.push(part);
    } else out.push(part);
  });
  return out;
}

export function Markdown({ text }: { text: string }) {
  const blocks: ReactNode[] = [];
  const parts = text.split(/```/);
  parts.forEach((part, i) => {
    if (i % 2 === 1) {
      const nl = part.indexOf('\n');
      const lang = nl > 0 ? part.slice(0, nl).trim() : '';
      const code = nl >= 0 ? part.slice(nl + 1) : part;
      blocks.push(
        <pre key={i} className="code" dir="ltr">
          {lang && <span className="lang">{lang}</span>}
          <code>{code.replace(/\n$/, '')}</code>
        </pre>,
      );
      return;
    }
    part.split(/\n{2,}/).forEach((para, j) => {
      if (!para.trim()) return;
      if (para.trim() === '---') {
        blocks.push(<hr key={`${i}-${j}`} />);
        return;
      }
      const lines = para.split('\n');
      if (lines.every((l) => /^\s*([-*]|\d+\.)\s/.test(l) || !l.trim())) {
        blocks.push(
          <ul key={`${i}-${j}`}>
            {lines.filter((l) => l.trim()).map((l, k) => <li key={k}>{inline(l.replace(/^\s*([-*]|\d+\.)\s/, ''), `${i}-${j}-${k}`)}</li>)}
          </ul>,
        );
        return;
      }
      blocks.push(
        <p key={`${i}-${j}`}>
          {lines.map((l, k) => (
            <span key={k}>
              {inline(l, `${i}-${j}-${k}`)}
              {k < lines.length - 1 && <br />}
            </span>
          ))}
        </p>,
      );
    });
  });
  return <div className="md">{blocks}</div>;
}
