// 底部高精度时间轴控制栏：支持 Play/Pause 自动步进、Prev/Next 单步穿梭、关键事件刻度点与实时进度滑块

import React from 'react';
import {
  ChevronLeft,
  ChevronRight,
  Clock,
  Pause,
  Play,
  SkipBack,
  SkipForward,
  Zap,
} from 'lucide-react';
import type { ExecutionNode } from '../types/chronodag';
import { getNodeKindMeta, shortHash } from '../utils/dagUtils';

interface TimelineScrubberBarProps {
  timeline: ExecutionNode[];
  currentIndex: number;
  isPlaying: boolean;
  playbackMs: number;
  bustNodeIds: Set<string>;
  activeBranch: string;
  onChangeIndex: (index: number) => void;
  onTogglePlay: () => void;
  onChangeSpeed: (ms: number) => void;
}

export const TimelineScrubberBar: React.FC<TimelineScrubberBarProps> = ({
  timeline,
  currentIndex,
  isPlaying,
  playbackMs,
  bustNodeIds,
  activeBranch,
  onChangeIndex,
  onTogglePlay,
  onChangeSpeed,
}) => {
  const maxIdx = Math.max(0, timeline.length - 1);
  const safeIdx = Math.min(Math.max(0, currentIndex), maxIdx);
  const currentNode = timeline[safeIdx] || null;
  const kindMeta = currentNode ? getNodeKindMeta(currentNode.kind) : null;

  return (
    <footer className="shrink-0 border-t border-space-700 bg-space-950/95 px-4 py-2.5 font-mono backdrop-blur">
      <div className="flex flex-wrap items-center gap-3">
        {/* 播放控制器组：跳至首步 / Prev / Play-Pause / Next / 跳至末步 */}
        <div className="flex items-center gap-1">
          <button
            type="button"
            onClick={() => onChangeIndex(0)}
            disabled={safeIdx <= 0}
            title="Jump to Root Step"
            className="rounded-md border border-space-700 bg-space-900 p-1.5 text-slate-300 transition hover:border-cyan-400/50 hover:text-signal-cyan disabled:opacity-35"
          >
            <SkipBack className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            onClick={() => onChangeIndex(Math.max(0, safeIdx - 1))}
            disabled={safeIdx <= 0}
            title="Previous Step"
            className="rounded-md border border-space-700 bg-space-900 px-2 py-1.5 text-xs text-slate-200 transition hover:border-cyan-400/50 hover:text-signal-cyan disabled:opacity-35"
          >
            <ChevronLeft className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            onClick={onTogglePlay}
            disabled={timeline.length <= 1}
            title={isPlaying ? 'Pause Time-Travel' : 'Play Time-Travel'}
            className={`flex items-center gap-1.5 rounded-md border px-3 py-1.5 text-xs font-bold transition ${
              isPlaying
                ? 'border-amber-400/60 bg-amber-500/20 text-signal-amber shadow-glow-amber'
                : 'border-cyan-400/60 bg-cyan-500/20 text-signal-cyan shadow-glow-cyan hover:bg-cyan-500/30'
            }`}
          >
            {isPlaying ? (
              <>
                <Pause className="h-3.5 w-3.5" />
                <span>PAUSE</span>
              </>
            ) : (
              <>
                <Play className="h-3.5 w-3.5" />
                <span>PLAY</span>
              </>
            )}
          </button>
          <button
            type="button"
            onClick={() => onChangeIndex(Math.min(maxIdx, safeIdx + 1))}
            disabled={safeIdx >= maxIdx}
            title="Next Step"
            className="rounded-md border border-space-700 bg-space-900 px-2 py-1.5 text-xs text-slate-200 transition hover:border-cyan-400/50 hover:text-signal-cyan disabled:opacity-35"
          >
            <ChevronRight className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            onClick={() => onChangeIndex(maxIdx)}
            disabled={safeIdx >= maxIdx}
            title="Jump to Branch Head"
            className="rounded-md border border-space-700 bg-space-900 p-1.5 text-slate-300 transition hover:border-cyan-400/50 hover:text-signal-cyan disabled:opacity-35"
          >
            <SkipForward className="h-3.5 w-3.5" />
          </button>

          {/* 倍速切换 */}
          <button
            type="button"
            onClick={() => onChangeSpeed(playbackMs === 900 ? 450 : 900)}
            className="ml-1 rounded-md border border-space-750 bg-space-900 px-2 py-1 text-[10px] text-slate-400 hover:text-slate-200 tabular-nums"
            title="Toggle Replay Speed"
          >
            {playbackMs === 900 ? '1.0x' : '2.0x'}
          </button>
        </div>

        {/* 中央高精度轨道刻度与 Range Scrubber */}
        <div className="flex min-w-[220px] flex-1 flex-col gap-1">
          <div className="relative flex items-center">
            <input
              type="range"
              aria-label="Time-Travel Step Slider"
              min={0}
              max={maxIdx}
              step={1}
              value={safeIdx}
              onChange={(e) => onChangeIndex(Number(e.target.value))}
              className="chrono-slider w-full z-10"
            />
          </div>
          {/* Perfetto 风格彩色微事件刻度点 */}
          <div className="flex h-2 w-full items-center justify-between px-1">
            {timeline.map((node, idx) => {
              const meta = getNodeKindMeta(node.kind);
              const isBust = bustNodeIds.has(node.id);
              const isCurrent = idx === safeIdx;
              return (
                <button
                  key={node.id}
                  type="button"
                  onClick={() => onChangeIndex(idx)}
                  title={`Step #${node.step}: [${node.kind}] ${node.label}`}
                  className="group relative flex h-2.5 flex-1 items-center justify-center"
                >
                  <span
                    className={`block rounded-full transition-all ${
                      isCurrent
                        ? 'h-2.5 w-2.5 ring-2 ring-white'
                        : isBust
                          ? 'h-2 w-2'
                          : 'h-1.5 w-1.5 opacity-75 group-hover:scale-125 group-hover:opacity-100'
                    }`}
                    style={{
                      backgroundColor: isBust ? '#FF4D6A' : meta.color,
                    }}
                  />
                </button>
              );
            })}
          </div>
        </div>

        {/* 右侧当前步精确坐标读数 */}
        {currentNode && kindMeta && (
          <div className="flex flex-wrap items-center gap-2 rounded-lg border border-space-750 bg-space-900/90 px-3 py-1.5 text-xs tabular-nums">
            <span className="text-slate-400">[{activeBranch}]</span>
            <span className="font-bold text-signal-cyan">
              STEP {safeIdx + 1}/{timeline.length} (#{currentNode.step})
            </span>
            <span
              className="rounded px-1.5 py-0.5 text-[10px] font-bold"
              style={{ color: kindMeta.color, backgroundColor: kindMeta.bg }}
            >
              {kindMeta.short}
            </span>
            <span className="max-w-[190px] truncate text-slate-200">
              {currentNode.label}
            </span>
            {bustNodeIds.has(currentNode.id) && (
              <span className="flex items-center gap-0.5 text-[10px] font-bold text-signal-crimson">
                <Zap className="h-3 w-3" /> BUST
              </span>
            )}
            <span className="hidden xl:flex items-center gap-1 text-[10px] text-slate-400">
              <Clock className="h-3 w-3" />
              FS:{shortHash(currentNode.fsTreeHash, 8)}
            </span>
          </div>
        )}
      </div>
    </footer>
  );
};
