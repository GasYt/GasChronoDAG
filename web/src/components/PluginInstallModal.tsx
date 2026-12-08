// 一键部署插件与多宿主接入弹窗（v0.2.0）
// 覆盖 Antigravity / Codex / Claude Code / DeepSeek / Cursor & Windsurf / Hermes & Generic MCP / JS & Python SDK

import React, { useEffect, useState } from 'react';
import {
  Check,
  Code2,
  Copy,
  Cpu,
  Plug,
  ShieldCheck,
  Sparkles,
  Terminal,
  Wrench,
  X,
} from 'lucide-react';

interface PluginInstallModalProps {
  open: boolean;
  onClose: () => void;
}

type HostTabId =
  | 'antigravity'
  | 'codex'
  | 'claude-code'
  | 'deepseek'
  | 'cursor-windsurf'
  | 'hermes-generic'
  | 'sdks';

interface CodeBlockItem {
  id: string;
  label: string;
  filename: string;
  language: string;
  code: string;
}

interface HostTabSpec {
  id: HostTabId;
  label: string;
  badge: string;
  headline: string;
  summary: string;
  installCmd: string;
  secondaryCmd?: {
    label: string;
    cmd: string;
  };
  highlights: string[];
  snippets: CodeBlockItem[];
}

const NATIVE_MCP_TOOLS = [
  'chronodag_xray',
  'chronodag_compile',
  'chronodag_bisect',
  'chronodag_fork',
  'chronodag_diff',
  'chronodag_inspect',
  'chronodag_snapshot',
  'chronodag_demo',
];

const HOST_TABS: HostTabSpec[] = [
  {
    id: 'antigravity',
    label: 'Antigravity',
    badge: 'Plugin Bundle',
    headline: 'Google Antigravity Native Plugin Bundle',
    summary:
      'Installs a self-contained plugin bundle under ~/.gemini/config/plugins/chronodag/ without touching global config.json. Registers the chronodag_mcp stdio server, SKILL.md playbook, and AGENTS.md rules.',
    installCmd: 'chronodag install antigravity',
    secondaryCmd: {
      label: 'Dry-Run / Uninstall',
      cmd: 'chronodag install antigravity --dry-run  # or: chronodag uninstall antigravity',
    },
    highlights: [
      'plugin.json + mcp_config.json (chronodag_mcp)',
      'skills/chronodag/SKILL.md + rules/AGENTS.md',
      'Zero edits to ~/.gemini/config/config.json',
    ],
    snippets: [
      {
        id: 'ag-mcp',
        label: 'MCP Server Manifest',
        filename: '~/.gemini/config/plugins/chronodag/mcp_config.json',
        language: 'JSON',
        code: `{
  "mcpServers": {
    "chronodag_mcp": {
      "command": "chronodag",
      "args": ["mcp-serve"],
      "env": {}
    }
  }
}`,
      },
      {
        id: 'ag-plugin',
        label: 'Plugin Descriptor',
        filename: '~/.gemini/config/plugins/chronodag/plugin.json',
        language: 'JSON',
        code: `{
  "name": "chronodag",
  "version": "0.2.0",
  "description": "Time-Travel Debugger, KV-Cache X-Ray & Context Compiler for AI Agents",
  "mcpConfig": "mcp_config.json",
  "skills": ["skills/chronodag/SKILL.md"],
  "rules": ["rules/AGENTS.md"]
}`,
      },
    ],
  },
  {
    id: 'codex',
    label: 'Codex',
    badge: 'TOML + Proxy',
    headline: 'OpenAI Codex CLI Integration',
    summary:
      'Idempotently merges [mcp_servers.chronodag] into ~/.codex/config.toml (creating an automatic .bak backup first) and supports transparent zero-code session recording via chronodag wrap -host codex.',
    installCmd: 'chronodag install codex',
    secondaryCmd: {
      label: 'Wrap Live Codex Session',
      cmd: 'chronodag wrap -host codex -out session.atrace -- codex "fix failing tests"',
    },
    highlights: [
      'Idempotent ~/.codex/config.toml merge + .bak backup',
      'Exposes all 8 native MCP tools inside Codex',
      'Auto-injects OPENAI_BASE_URL for proxy recording',
    ],
    snippets: [
      {
        id: 'codex-toml',
        label: 'Codex TOML Config Snippet',
        filename: '~/.codex/config.toml',
        language: 'TOML',
        code: `[mcp_servers.chronodag]
command = "chronodag"
args = ["mcp-serve"]
startup_timeout_sec = 10
tool_timeout_sec = 60`,
      },
    ],
  },
  {
    id: 'claude-code',
    label: 'Claude Code',
    badge: 'MCP + Anthropic',
    headline: 'Claude Code & Claude Desktop Integration',
    summary:
      'Idempotently merges mcpServers.chronodag into Claude Code / Claude Desktop JSON settings with automatic .bak backup, plus transparent Anthropic SSE proxy recording with BP-4 block cache X-Ray.',
    installCmd: 'chronodag install claude-code',
    secondaryCmd: {
      label: 'Claude Desktop / Wrap Session',
      cmd: 'chronodag install claude-desktop  # wrap: chronodag wrap -host claude -- claude',
    },
    highlights: [
      'Safe JSON merge into .mcp.json & Claude Desktop config',
      'Auto-injects ANTHROPIC_BASE_URL for transparent capture',
      'Full Anthropic BP-4 KV-Cache X-Ray & ContextCC -O3',
    ],
    snippets: [
      {
        id: 'claude-json',
        label: 'Project or Global MCP Config',
        filename: '.mcp.json',
        language: 'JSON',
        code: `{
  "mcpServers": {
    "chronodag": {
      "command": "chronodag",
      "args": ["mcp-serve"]
    }
  }
}`,
      },
    ],
  },
  {
    id: 'deepseek',
    label: 'DeepSeek',
    badge: '64-Tok 90% Off',
    headline: 'DeepSeek Context Caching (64-Tok • 90% Discount)',
    summary:
      'Generates ready-to-run DeepSeek proxy scripts targeting https://api.deepseek.com with DEEPSEEK_BASE_URL / OPENAI_BASE_URL injection, paired with native 64-token block-aligned Context Caching X-Ray ($0.028/1M cached read vs $0.28/1M miss).',
    installCmd: 'chronodag install deepseek',
    secondaryCmd: {
      label: 'Record DeepSeek Agent Run',
      cmd: 'chronodag wrap -host deepseek -out deepseek-run.atrace -- python agent.py',
    },
    highlights: [
      '64-token physical block alignment & min-prefix threshold',
      '90% Context Caching discount modeling ($0.028 / 1M tok)',
      'Supports deepseek-chat & deepseek-reasoner via OpenAI wire',
    ],
    snippets: [
      {
        id: 'ds-env',
        label: 'Transparent Proxy Environment',
        filename: 'deepseek-proxy.env',
        language: 'SHELL',
        code: `# Start transparent recorder targeting api.deepseek.com
chronodag serve -mode record -upstream https://api.deepseek.com -out run.atrace

# Point any OpenAI/DeepSeek client at ChronoDAG proxy
export DEEPSEEK_BASE_URL="http://127.0.0.1:8787/v1"
export OPENAI_BASE_URL="http://127.0.0.1:8787/v1"

# Analyze 64-token KV prefix hits & compile -O3
chronodag xray -backend deepseek run.atrace
chronodag compile -O3 -backend deepseek run.atrace`,
      },
    ],
  },
  {
    id: 'cursor-windsurf',
    label: 'Cursor & Windsurf',
    badge: 'IDE MCP',
    headline: 'Cursor, Windsurf & Cline IDE Integration',
    summary:
      'One-command idempotent MCP registration for Cursor (~/.cursor/mcp.json), Windsurf (~/.codeium/windsurf/mcp_config.json), and Cline/Roo Code with automatic backup and clean uninstall rollback.',
    installCmd: 'chronodag install cursor',
    secondaryCmd: {
      label: 'Windsurf / Cline Commands',
      cmd: 'chronodag install windsurf  # or: chronodag install cline',
    },
    highlights: [
      'Works with Cursor, Windsurf, Cline & Roo Code',
      'Automatic .bak backup before modifying IDE JSON',
      'Invoke chronodag_xray / bisect / compile right in chat',
    ],
    snippets: [
      {
        id: 'ide-mcp',
        label: 'Standard IDE mcpServers Block',
        filename: '~/.cursor/mcp.json',
        language: 'JSON',
        code: `{
  "mcpServers": {
    "chronodag": {
      "command": "chronodag",
      "args": ["mcp-serve"],
      "disabled": false
    }
  }
}`,
      },
    ],
  },
  {
    id: 'hermes-generic',
    label: 'Hermes & Generic MCP',
    badge: 'Universal Stdio',
    headline: 'Hermes, OpenHands & Any MCP 2024-11-05 / 2025-03-26 Host',
    summary:
      'Standard newline-delimited JSON-RPC 2.0 stdio server (stderr-only logging, stdout strictly pure JSON-RPC). Print universal JSON + TOML + Proxy environment templates for any custom agent harness.',
    installCmd: 'chronodag install hermes',
    secondaryCmd: {
      label: 'Print Generic Templates / Install All',
      cmd: 'chronodag install generic --print  # or: chronodag install all --dry-run',
    },
    highlights: [
      'Strict MCP 2024-11-05 & 2025-03-26 JSON-RPC 2.0 stdio',
      'Zero stdout log pollution (all diagnostics routed to stderr)',
      '8 native tools + capsule resources inspection',
    ],
    snippets: [
      {
        id: 'hermes-json',
        label: 'Universal MCP JSON + Stdio Smoke Test',
        filename: 'mcp-universal.json',
        language: 'JSON',
        code: `{
  "mcpServers": {
    "chronodag": {
      "transport": "stdio",
      "command": "chronodag",
      "args": ["mcp-serve"]
    }
  }
}`,
      },
    ],
  },
  {
    id: 'sdks',
    label: 'JS & Python SDK',
    badge: 'Zero-Dep SDKs',
    headline: 'Zero-Dependency @chronodag/sdk (JS/TS) & Python SDK',
    summary:
      'Embed ChronoDAG directly inside Node.js/TypeScript or Python agent pipelines: transparent fetch/HTTP recording, programmatic MCP tool invocation, DeepSeekAdapter, and offline browser/Node WASM execution.',
    installCmd: 'pip install -e ./sdk/python  # Python 3.10+, zero external deps',
    secondaryCmd: {
      label: 'JS/TS SDK Test (Node 20+ ESM)',
      cmd: 'cd sdk/js && npm test  # @chronodag/sdk (zero runtime dependencies)',
    },
    highlights: [
      'JS/TS: ChronoDAGClient, createFetchInterceptor, ChronoDAGMCPClient, ChronoDAGWasm',
      'Python: ChronoSession, @trace, DeepSeekAdapter, ChronoDAGPlugin',
      '100% pure standard library — zero bloated transitive deps',
    ],
    snippets: [
      {
        id: 'js-sdk-snippet',
        label: 'JavaScript / TypeScript (@chronodag/sdk)',
        filename: 'agent.mjs',
        language: 'JS',
        code: `import { ChronoDAGMCPClient, createFetchInterceptor } from '@chronodag/sdk';

// 1. Call any of the 8 native MCP tools programmatically over stdio
const mcp = new ChronoDAGMCPClient({ binary: 'chronodag' });
await mcp.connect();
const xray = await mcp.callTool('chronodag_xray', {
  capsule: 'session.atrace',
  backend: 'deepseek',
});
await mcp.close();

// 2. Or transparently intercept fetch() for OpenAI / Anthropic / DeepSeek SDKs
const tracedFetch = createFetchInterceptor({ proxyUrl: 'http://127.0.0.1:8787' });`,
      },
      {
        id: 'py-sdk-snippet',
        label: 'Python SDK (chronodag)',
        filename: 'agent.py',
        language: 'PYTHON',
        code: `from chronodag import ChronoSession, ChronoDAGPlugin, DeepSeekAdapter

# Install plugin or query MCP tools directly from Python
plugin = ChronoDAGPlugin()
report = plugin.mcp_call("chronodag_compile", {
    "capsule": "session.atrace", "optLevel": "O3", "backend": "deepseek"
})

# Record a DeepSeek agent run & replay deterministically at zero token cost
with ChronoSession("run.atrace", upstream=DeepSeekAdapter.DEFAULT_UPSTREAM) as s:
    env = s.env_for_deepseek()  # sets DEEPSEEK_BASE_URL & OPENAI_BASE_URL`,
      },
    ],
  },
];

export const PluginInstallModal: React.FC<PluginInstallModalProps> = ({
  open,
  onClose,
}) => {
  const [activeTabId, setActiveTabId] = useState<HostTabId>('antigravity');
  const [copiedId, setCopiedId] = useState<string>('');

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, onClose]);

  if (!open) return null;

  const activeTab =
    HOST_TABS.find((t) => t.id === activeTabId) || HOST_TABS[0];

  const fallbackCopy = (text: string) => {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', 'true');
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    ta.style.pointerEvents = 'none';
    document.body.appendChild(ta);
    ta.select();
    try {
      document.execCommand('copy');
    } catch {
      // 无剪贴板权限环境下静默兜底，避免未捕获异常
    } finally {
      document.body.removeChild(ta);
    }
  };

  const handleCopy = (id: string, text: string) => {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      void navigator.clipboard.writeText(text).catch(() => {
        fallbackCopy(text);
      });
    } else {
      fallbackCopy(text);
    }
    setCopiedId(id);
    window.setTimeout(() => {
      setCopiedId((cur) => (cur === id ? '' : cur));
    }, 1600);
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="Plug and Deploy ChronoDAG Universal Plugin"
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4 backdrop-blur-sm"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="flex max-h-[88vh] w-full max-w-4xl flex-col overflow-hidden rounded-2xl border border-cyan-500/40 bg-space-900 font-mono shadow-glow-cyan">
        {/* 弹窗头部 */}
        <div className="flex items-center justify-between gap-3 border-b border-space-800 bg-space-950/90 px-5 py-3.5">
          <div className="flex items-center gap-3">
            <div className="flex h-9 w-9 items-center justify-center rounded-lg border border-emerald-400/50 bg-emerald-500/15 shadow-glow-emerald">
              <Plug className="h-4 w-4 text-signal-emerald" />
            </div>
            <div>
              <div className="flex items-center gap-2">
                <h2 className="text-sm font-bold tracking-wider text-white">
                  PLUG &amp; DEPLOY — UNIVERSAL MCP &amp; SDK MATRIX
                </h2>
                <span className="rounded border border-emerald-500/35 bg-emerald-950/40 px-1.5 py-0.5 text-[10px] font-bold text-signal-emerald">
                  v0.2.0
                </span>
              </div>
              <p className="text-[11px] text-slate-400">
                One-command idempotent installer + 8 native stdio MCP tools + zero-dep JS/Python SDKs
              </p>
            </div>
          </div>

          <button
            type="button"
            onClick={onClose}
            aria-label="Close Plug and Deploy Modal"
            className="rounded-lg border border-space-750 bg-space-900 p-1.5 text-slate-400 transition hover:border-space-600 hover:bg-space-800 hover:text-white"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* 7 大宿主与 SDK Tab 切换栏 */}
        <div
          className="flex flex-wrap items-center gap-1.5 border-b border-space-800 bg-space-950/60 px-5 py-2.5"
          role="tablist"
          aria-label="Host Integration Targets"
        >
          {HOST_TABS.map((tab) => {
            const active = tab.id === activeTab.id;
            return (
              <button
                key={tab.id}
                type="button"
                role="tab"
                aria-selected={active}
                onClick={() => setActiveTabId(tab.id)}
                className={`flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs transition ${
                  active
                    ? 'border-cyan-400/70 bg-cyan-500/20 text-signal-cyan shadow-glow-cyan font-bold'
                    : 'border-space-750 bg-space-900/80 text-slate-300 hover:border-space-600 hover:text-white'
                }`}
              >
                <span>{tab.label}</span>
                <span className="hidden sm:inline rounded bg-space-950/80 px-1.5 py-0.2 text-[9px] text-slate-400">
                  {tab.badge}
                </span>
              </button>
            );
          })}
        </div>

        {/* 主体内容滚动区 */}
        <div className="flex-1 overflow-y-auto p-5 space-y-4 text-xs">
          {/* 当前宿主概览卡 */}
          <div className="rounded-xl border border-space-750 bg-space-950/75 p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <Sparkles className="h-4 w-4 text-signal-cyan" />
                <h3 className="text-sm font-bold text-white">
                  {activeTab.headline}
                </h3>
              </div>
              <span className="rounded border border-cyan-500/30 bg-cyan-950/30 px-2 py-0.5 text-[10px] font-semibold text-signal-cyan">
                {activeTab.badge}
              </span>
            </div>
            <p className="mt-1.5 text-[11px] leading-relaxed text-slate-300">
              {activeTab.summary}
            </p>
            <div className="mt-3 flex flex-wrap gap-2">
              {activeTab.highlights.map((hl) => (
                <span
                  key={hl}
                  className="inline-flex items-center gap-1 rounded-md border border-space-750 bg-space-900 px-2 py-1 text-[10px] text-emerald-300"
                >
                  <ShieldCheck className="h-3 w-3 shrink-0 text-signal-emerald" />
                  {hl}
                </span>
              ))}
            </div>
          </div>

          {/* 一键安装命令块 */}
          <div className="space-y-2">
            <div className="flex items-center justify-between text-[11px] text-slate-400">
              <span className="flex items-center gap-1.5 font-bold uppercase tracking-wider text-signal-emerald">
                <Terminal className="h-3.5 w-3.5" />
                One-Click Install Command
              </span>
              <span>Idempotent • Auto .bak Backup</span>
            </div>
            <div className="flex items-center justify-between gap-3 rounded-xl border border-emerald-500/40 bg-[#070A0F] px-3.5 py-2.5">
              <code className="overflow-x-auto whitespace-nowrap text-xs font-bold text-emerald-200">
                $ {activeTab.installCmd}
              </code>
              <button
                type="button"
                onClick={() => handleCopy(`cmd-${activeTab.id}`, activeTab.installCmd)}
                className={`flex shrink-0 items-center gap-1.5 rounded-lg border px-2.5 py-1 text-[11px] font-bold transition ${
                  copiedId === `cmd-${activeTab.id}`
                    ? 'border-emerald-400 bg-emerald-500/25 text-signal-emerald'
                    : 'border-space-700 bg-space-900 text-slate-200 hover:border-cyan-400/60 hover:text-signal-cyan'
                }`}
              >
                {copiedId === `cmd-${activeTab.id}` ? (
                  <>
                    <Check className="h-3.5 w-3.5" />
                    <span>Copied!</span>
                  </>
                ) : (
                  <>
                    <Copy className="h-3.5 w-3.5" />
                    <span>Copy</span>
                  </>
                )}
              </button>
            </div>

            {activeTab.secondaryCmd && (
              <div className="flex items-center justify-between gap-3 rounded-lg border border-space-800 bg-space-950/90 px-3.5 py-2">
                <div className="flex min-w-0 items-center gap-2">
                  <span className="shrink-0 rounded bg-space-850 px-1.5 py-0.5 text-[10px] text-slate-400">
                    {activeTab.secondaryCmd.label}
                  </span>
                  <code className="truncate text-[11px] text-slate-300">
                    {activeTab.secondaryCmd.cmd}
                  </code>
                </div>
                <button
                  type="button"
                  onClick={() =>
                    handleCopy(
                      `sec-${activeTab.id}`,
                      activeTab.secondaryCmd!.cmd
                    )
                  }
                  className={`flex shrink-0 items-center gap-1 rounded border px-2 py-0.5 text-[10px] font-semibold transition ${
                    copiedId === `sec-${activeTab.id}`
                      ? 'border-emerald-400 bg-emerald-500/20 text-signal-emerald'
                      : 'border-space-750 bg-space-900 text-slate-300 hover:text-signal-cyan'
                  }`}
                >
                  {copiedId === `sec-${activeTab.id}` ? (
                    <>
                      <Check className="h-3 w-3" />
                      <span>Copied</span>
                    </>
                  ) : (
                    <>
                      <Copy className="h-3 w-3" />
                      <span>Copy</span>
                    </>
                  )}
                </button>
              </div>
            )}
          </div>

          {/* 标准配置文件 / SDK 代码片段 */}
          <div className="space-y-3">
            {activeTab.snippets.map((snip) => {
              const isCopied = copiedId === snip.id;
              return (
                <div
                  key={snip.id}
                  className="overflow-hidden rounded-xl border border-space-750 bg-[#070A0F]"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 border-b border-space-800 bg-space-950/90 px-3.5 py-2">
                    <div className="flex items-center gap-2 min-w-0">
                      <Code2 className="h-3.5 w-3.5 shrink-0 text-signal-cyan" />
                      <span className="font-bold text-slate-200">
                        {snip.label}
                      </span>
                      <span className="truncate rounded bg-space-900 px-2 py-0.5 text-[10px] text-amber-300">
                        {snip.filename}
                      </span>
                    </div>

                    <div className="flex items-center gap-2">
                      <span className="rounded border border-space-750 bg-space-900 px-1.5 py-0.5 text-[10px] text-slate-400">
                        {snip.language}
                      </span>
                      <button
                        type="button"
                        onClick={() => handleCopy(snip.id, snip.code)}
                        className={`flex items-center gap-1 rounded-md border px-2.5 py-1 text-[11px] font-bold transition ${
                          isCopied
                            ? 'border-emerald-400 bg-emerald-500/25 text-signal-emerald'
                            : 'border-space-700 bg-space-900 text-slate-200 hover:border-cyan-400/60 hover:text-signal-cyan'
                        }`}
                      >
                        {isCopied ? (
                          <>
                            <Check className="h-3 w-3" />
                            <span>Copied!</span>
                          </>
                        ) : (
                          <>
                            <Copy className="h-3 w-3" />
                            <span>Copy Snippet</span>
                          </>
                        )}
                      </button>
                    </div>
                  </div>
                  <pre className="max-h-56 overflow-auto p-3.5 text-[11px] leading-relaxed text-slate-200">
                    {snip.code}
                  </pre>
                </div>
              );
            })}
          </div>

          {/* 8 大原生 MCP Tools 能力速览条 */}
          <div className="rounded-xl border border-space-800 bg-space-950/60 p-3">
            <div className="mb-2 flex items-center justify-between text-[10px] uppercase tracking-wider text-slate-400">
              <span className="flex items-center gap-1.5 font-bold text-signal-amber">
                <Wrench className="h-3.5 w-3.5" />
                8 Native MCP Tools Exposed by chronodag mcp-serve
              </span>
              <span className="flex items-center gap-1 text-slate-500">
                <Cpu className="h-3 w-3" /> Stdio JSON-RPC 2.0
              </span>
            </div>
            <div className="flex flex-wrap gap-1.5">
              {NATIVE_MCP_TOOLS.map((tool) => (
                <span
                  key={tool}
                  className="rounded border border-amber-500/30 bg-amber-950/20 px-2 py-0.5 text-[10px] font-semibold text-amber-200"
                >
                  {tool}()
                </span>
              ))}
            </div>
          </div>
        </div>

        {/* 弹窗底栏：全宿主一键安装快捷复制 + 关闭按钮 */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-space-800 bg-space-950/90 px-5 py-3 text-xs">
          <div className="flex items-center gap-2 text-[11px] text-slate-400">
            <span>Deploy everywhere at once:</span>
            <button
              type="button"
              onClick={() =>
                handleCopy('install-all', 'chronodag install all --dry-run')
              }
              className="flex items-center gap-1.5 rounded-md border border-space-700 bg-space-900 px-2.5 py-1 text-[11px] font-semibold text-signal-cyan hover:border-cyan-400/60"
            >
              <span>chronodag install all --dry-run</span>
              {copiedId === 'install-all' ? (
                <Check className="h-3 w-3 text-signal-emerald" />
              ) : (
                <Copy className="h-3 w-3" />
              )}
            </button>
          </div>

          <button
            type="button"
            onClick={onClose}
            className="rounded-lg border border-space-700 bg-space-900 px-4 py-1.5 text-xs font-semibold text-slate-200 transition hover:border-cyan-400/50 hover:text-white"
          >
            Close (Esc)
          </button>
        </div>
      </div>
    </div>
  );
};
