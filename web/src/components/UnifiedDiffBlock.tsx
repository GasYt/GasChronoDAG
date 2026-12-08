// 通用行级 Unified Code Diff 高亮渲染组件（红删绿增 + Hunk 头 + 双栏行号）

import React from 'react';

interface UnifiedDiffBlockProps {
  unifiedDiff: string;
  emptyText?: string;
  maxHeightClass?: string;
}

interface ParsedDiffLine {
  kind: 'meta' | 'hunk' | 'add' | 'del' | 'ctx';
  oldLine: number | null;
  newLine: number | null;
  raw: string;
}

function parseUnifiedDiff(diff: string): ParsedDiffLine[] {
  if (!diff || !diff.trim()) return [];
  const rawLines = diff.replace(/\r\n/g, '\n').split('\n');
  const result: ParsedDiffLine[] = [];
  let oldNum = 1;
  let newNum = 1;

  for (const line of rawLines) {
    if (
      line.startsWith('--- ') ||
      line.startsWith('+++ ') ||
      line.startsWith('diff --git') ||
      line.startsWith('index ')
    ) {
      result.push({ kind: 'meta', oldLine: null, newLine: null, raw: line });
      continue;
    }

    const hunkMatch = /^@@\s+-(\d+)(?:,\d+)?\s+\+(\d+)(?:,\d+)?\s+@@/.exec(
      line
    );
    if (hunkMatch) {
      oldNum = parseInt(hunkMatch[1], 10);
      newNum = parseInt(hunkMatch[2], 10);
      result.push({ kind: 'hunk', oldLine: null, newLine: null, raw: line });
      continue;
    }

    if (line.startsWith('+')) {
      result.push({
        kind: 'add',
        oldLine: null,
        newLine: newNum++,
        raw: line,
      });
    } else if (line.startsWith('-')) {
      result.push({
        kind: 'del',
        oldLine: oldNum++,
        newLine: null,
        raw: line,
      });
    } else {
      result.push({
        kind: 'ctx',
        oldLine: oldNum++,
        newLine: newNum++,
        raw: line,
      });
    }
  }

  return result;
}

export const UnifiedDiffBlock: React.FC<UnifiedDiffBlockProps> = ({
  unifiedDiff,
  emptyText = 'No line-level changes in this snapshot delta.',
  maxHeightClass = 'max-h-[420px]',
}) => {
  const lines = parseUnifiedDiff(unifiedDiff);

  if (lines.length === 0) {
    return (
      <div className="rounded-lg border border-space-750 bg-space-950/70 px-4 py-6 text-center font-mono text-xs text-slate-500">
        {emptyText}
      </div>
    );
  }

  return (
    <div
      className={`overflow-auto rounded-lg border border-space-750 bg-[#070A0F] font-mono text-xs leading-5 ${maxHeightClass}`}
    >
      <table className="w-full border-collapse">
        <tbody>
          {lines.map((ln, idx) => {
            let rowCls = 'text-slate-300';
            let gutterCls = 'text-slate-600 bg-space-950/80';
            if (ln.kind === 'add') {
              rowCls =
                'bg-emerald-500/15 text-emerald-200 border-l-2 border-l-signal-emerald';
              gutterCls = 'bg-emerald-950/50 text-emerald-400/80';
            } else if (ln.kind === 'del') {
              rowCls =
                'bg-rose-500/15 text-rose-200 border-l-2 border-l-signal-crimson';
              gutterCls = 'bg-rose-950/50 text-rose-400/80';
            } else if (ln.kind === 'hunk') {
              rowCls = 'bg-cyan-950/40 text-signal-cyan font-semibold';
              gutterCls = 'bg-cyan-950/50 text-cyan-400/70';
            } else if (ln.kind === 'meta') {
              rowCls = 'bg-space-900 text-slate-400';
              gutterCls = 'bg-space-900 text-slate-600';
            }

            return (
              <tr key={idx} className={rowCls}>
                <td
                  className={`w-11 select-none border-r border-space-800 px-2 text-right tabular-nums ${gutterCls}`}
                >
                  {ln.oldLine ?? ''}
                </td>
                <td
                  className={`w-11 select-none border-r border-space-800 px-2 text-right tabular-nums ${gutterCls}`}
                >
                  {ln.newLine ?? ''}
                </td>
                <td className="whitespace-pre px-3 py-0.5">{ln.raw}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
};
