# `@chronodag/sdk` — Zero-Dependency Universal JS/TS SDK

Zero external runtime dependencies (`"dependencies": {}`), pure ESM with full TypeScript `.d.ts` definitions. Works across Node.js 18+ and modern browsers.

## Capabilities

- **`ChronoDAGClient`**: Typed wrapper around the native `chronodag` CLI (`xray`, `compile`, `bisect`, `diff`, `fork`, `demo`, `install`, `uninstall`).
- **`createFetchInterceptor()` & `ChronoDAGProxySession`**: Zero-intrusion `fetch` wrapper redirecting **OpenAI**, **Anthropic**, **Google Gemini**, and **DeepSeek** JS/TS SDK traffic through ChronoDAG's transparent HTTP/SSE proxy (`record` / `replay` / `fork`).
- **`ChronoDAGMCPClient`**: Native stdio JSON-RPC 2.0 MCP client driving all 8 tools exposed by `chronodag mcp-serve`.
- **`ChronoDAGWasm`**: Offline loader for `chronodag.wasm` in Node.js and browsers (0 backend server required).

## Quickstart

```js
import {
  ChronoDAGProxySession,
  ChronoDAGMCPClient,
  ChronoDAGWasm,
  createFetchInterceptor,
} from "@chronodag/sdk";

// 1. Intercept DeepSeek / OpenAI / Anthropic fetch transparently
const session = new ChronoDAGProxySession({
  capsulePath: "./deepseek-trace.atrace",
  mode: "record",
  upstreamUrl: "https://api.deepseek.com",
});
await session.start();
const deepseekOpts = session.clientOptions("deepseek", process.env.DEEPSEEK_API_KEY);
// Pass `deepseekOpts` directly to `new OpenAI(deepseekOpts)`!
await session.close();

// 2. Drive all 8 native MCP tools over stdio JSON-RPC 2.0
const mcp = new ChronoDAGMCPClient();
await mcp.connect();
const tools = await mcp.listTools();
const xray = await mcp.xray({ capsule: "kv-cache-avalanche.atrace", backend: "deepseek" });
await mcp.close();

// 3. Offline WASM execution (zero CLI, zero network)
const wasm = await ChronoDAGWasm.load();
const meta = await wasm.loadCapsuleFile("auth-jwt-regression.atrace");
const bisect = wasm.runCausalBisect(meta.id, "main");
```

## Running Tests

```bash
cd sdk/js
npm test
```
