import assert from "node:assert/strict";
import fs from "node:fs";
import fsp from "node:fs/promises";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

import {
  ChronoDAGClient,
  ChronoDAGMCPClient,
  ChronoDAGProxySession,
  ChronoDAGWasm,
  createFetchInterceptor,
  findChronoDAGBinary,
} from "../src/index.mjs";

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const REPO_ROOT = path.resolve(__dirname, "..", "..", "..");
const FIXTURES_DIR = path.join(REPO_ROOT, "core", "examples", "fixtures");
const AUTH_CAPSULE = path.join(FIXTURES_DIR, "auth-jwt-regression.atrace");
const KV_CAPSULE = path.join(FIXTURES_DIR, "kv-cache-avalanche.atrace");

function startMockUpstreamServer() {
  let hitCount = 0;
  const server = http.createServer((req, res) => {
    let body = "";
    req.on("data", (chunk) => {
      body += chunk.toString("utf8");
    });
    req.on("end", () => {
      hitCount += 1;
      const seq = hitCount;
      let parsed = {};
      try {
        parsed = JSON.parse(body || "{}");
      } catch {
        parsed = {};
      }
      const reply = `js-mock-turn-${seq}:${parsed.model || "deepseek-chat"}`;
      const resp = JSON.stringify({
        id: `chatcmpl_js_${seq}`,
        object: "chat.completion",
        model: parsed.model || "deepseek-chat",
        choices: [
          {
            index: 0,
            message: { role: "assistant", content: reply },
            finish_reason: "stop",
          },
        ],
        usage: { prompt_tokens: 128, completion_tokens: 24, total_tokens: 152 },
      });
      res.writeHead(200, {
        "Content-Type": "application/json",
        "Content-Length": Buffer.byteLength(resp),
      });
      res.end(resp);
    });
  });

  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      resolve({
        baseUrl: `http://127.0.0.1:${addr.port}`,
        getHits: () => hitCount,
        close: () => new Promise((done) => server.close(() => done())),
      });
    });
  });
}

test("createFetchInterceptor rewrites OpenAI/Anthropic/Gemini/DeepSeek hosts and preserves others", async () => {
  const captured = [];
  const fakeFetch = async (url, init) => {
    captured.push({ url: String(url), headers: new Headers(init?.headers) });
    return new Response(JSON.stringify({ ok: true }), { status: 200 });
  };

  const intercepted = createFetchInterceptor({
    proxyUrl: "http://127.0.0.1:18787",
    mode: "record",
    branch: "exp/deepseek",
    baseFetch: fakeFetch,
  });

  await intercepted("https://api.deepseek.com/v1/chat/completions", { method: "POST", body: "{}" });
  await intercepted("https://api.anthropic.com/v1/messages", { method: "POST", body: "{}" });
  await intercepted("https://api.openai.com/v1/chat/completions", { method: "POST", body: "{}" });
  await intercepted("https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-pro:generateContent", {
    method: "POST",
    body: "{}",
  });
  await intercepted("https://example.com/health", { method: "GET" });

  assert.equal(captured.length, 5);
  assert.equal(captured[0].url, "http://127.0.0.1:18787/v1/chat/completions");
  assert.equal(captured[0].headers.get("x-chronodag-provider"), "deepseek");
  assert.equal(captured[0].headers.get("x-chronodag-branch"), "exp/deepseek");
  assert.equal(captured[0].headers.get("x-chronodag-upstream"), "https://api.deepseek.com");

  assert.equal(captured[1].url, "http://127.0.0.1:18787/v1/messages");
  assert.equal(captured[1].headers.get("x-chronodag-provider"), "anthropic");

  assert.equal(captured[2].headers.get("x-chronodag-provider"), "openai");
  assert.equal(captured[3].headers.get("x-chronodag-provider"), "gemini");

  // Unrelated origin must pass through untouched
  assert.equal(captured[4].url, "https://example.com/health");
  assert.equal(captured[4].headers.get("x-chronodag-provider"), null);

  // Global install / restore check
  const origFetch = globalThis.fetch;
  intercepted.installGlobal();
  assert.equal(globalThis.fetch, intercepted);
  intercepted.restoreGlobal();
  assert.equal(globalThis.fetch, origFetch);
});

test("ChronoDAGClient runs xray, compile (deepseek & anthropic), bisect, and install --dry-run", async () => {
  const bin = findChronoDAGBinary();
  assert.ok(fs.existsSync(bin));

  const client = new ChronoDAGClient({ binaryPath: bin });

  const xrayDS = await client.xray(KV_CAPSULE, { backend: "deepseek" });
  assert.equal(xrayDS.backend, "deepseek");
  assert.equal(xrayDS.policy.blockSizeTokens, 64);
  assert.ok(xrayDS.totalSteps > 0);

  const compDS = await client.compile(KV_CAPSULE, { optLevel: "O1", backend: "deepseek" });
  assert.equal(compDS.optLevel, "O1");
  assert.equal(compDS.backend, "deepseek");
  assert.ok(compDS.afterCacheHitRate > compDS.beforeCacheHitRate);
  assert.ok(compDS.savingsPct > 50);

  const bis = await client.bisect(AUTH_CAPSULE);
  assert.equal(bis.culpritStep, 19);

  const dryInstall = await client.install("all", { dryRun: true, print: true });
  assert.ok(dryInstall.stdout.includes("antigravity") || dryInstall.stdout.includes("codex"));
});

test("ChronoDAGProxySession records DeepSeek/OpenAI traffic and replays deterministically at 0 tokens", async () => {
  const tmpDir = await fsp.mkdtemp(path.join(os.tmpdir(), "cdag-js-proxy-"));
  const capsulePath = path.join(tmpDir, "js-deepseek-session.atrace");
  const mock = await startMockUpstreamServer();

  let recordedReply = "";
  try {
    const rec = new ChronoDAGProxySession({
      capsulePath,
      mode: "record",
      upstreamUrl: mock.baseUrl,
      branch: "main",
    });
    await rec.start();
    try {
      const opts = rec.clientOptions("deepseek", "sk-test");
      assert.ok(String(opts.baseURL).endsWith("/v1"));

      const res = await rec.fetch(`${opts.baseURL}/chat/completions`, {
        method: "POST",
        headers: { "Content-Type": "application/json", ...opts.defaultHeaders },
        body: JSON.stringify({
          model: "deepseek-chat",
          messages: [{ role: "user", content: "Check KV cache alignment." }],
        }),
      });
      assert.equal(res.status, 200);
      const data = await res.json();
      recordedReply = data.choices[0].message.content;
      assert.equal(recordedReply, "js-mock-turn-1:deepseek-chat");
      assert.equal(mock.getHits(), 1);
    } finally {
      await rec.close();
    }
  } finally {
    await mock.close();
  }

  // Upstream server is now completely stopped -> replay must succeed with 0 upstream hits
  assert.ok(fs.existsSync(capsulePath));
  const replay = new ChronoDAGProxySession({
    capsulePath,
    mode: "replay",
    branch: "main",
  });
  await replay.start();
  try {
    const res = await replay.fetch(`${replay.proxyUrl}/v1/chat/completions`, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-ChronoDAG-Provider": "deepseek" },
      body: JSON.stringify({
        model: "deepseek-chat",
        messages: [{ role: "user", content: "Check KV cache alignment." }],
      }),
    });
    assert.equal(res.status, 200);
    assert.equal(res.headers.get("x-chronodag-zero-token"), "true");
    const data = await res.json();
    assert.equal(data.choices[0].message.content, recordedReply);
  } finally {
    await replay.close();
    await fsp.rm(tmpDir, { recursive: true, force: true });
  }
});

test("ChronoDAGWasm loads chronodag.wasm offline in Node and runs DeepSeek KV analysis & bisect", async () => {
  const wasm = await ChronoDAGWasm.load();
  const meta = await wasm.loadCapsuleFile(AUTH_CAPSULE);
  assert.equal(meta.id, "auth-jwt-regression");

  const dag = wasm.getDAG(meta.id);
  assert.ok(Object.keys(dag.nodes).length >= 32);

  const bisect = wasm.runCausalBisect(meta.id, "main");
  assert.equal(bisect.culpritStep, 19);

  const kvMeta = await wasm.loadCapsuleFile(KV_CAPSULE);
  const dsXray = wasm.analyzeKVCache(kvMeta.id, "main", "deepseek");
  assert.equal(dsXray.backend, "deepseek");
  assert.equal(dsXray.policy.blockSizeTokens, 64);

  const dsComp = wasm.compileContext(kvMeta.id, "main", "O1", "deepseek");
  assert.ok(dsComp.afterCacheHitRate > 0.8);
});

test("ChronoDAGMCPClient drives chronodag mcp-serve over stdio JSON-RPC 2.0 across all 8 native tools", async () => {
  const tmpDir = await fsp.mkdtemp(path.join(os.tmpdir(), "cdag-js-mcp-"));
  const snapDirA = path.join(tmpDir, "ws_a");
  const snapDirB = path.join(tmpDir, "ws_b");
  const demoOut = path.join(tmpDir, "demo_out");
  const forkOut = path.join(tmpDir, "forked.atrace");

  await fsp.mkdir(snapDirA, { recursive: true });
  await fsp.mkdir(snapDirB, { recursive: true });
  await fsp.writeFile(path.join(snapDirA, "app.go"), "package main\nconst V = 1\n");
  await fsp.writeFile(path.join(snapDirB, "app.go"), "package main\nconst V = 2\n");

  const mcp = new ChronoDAGMCPClient();
  try {
    const init = await mcp.connect();
    assert.equal(init.serverInfo.name, "chronodag");

    await mcp.ping();

    const tools = await mcp.listTools();
    assert.equal(tools.length, 8);
    const toolNames = new Set(tools.map((t) => t.name));
    for (const expected of [
      "chronodag_xray",
      "chronodag_compile",
      "chronodag_bisect",
      "chronodag_fork",
      "chronodag_diff",
      "chronodag_inspect",
      "chronodag_snapshot",
      "chronodag_demo",
    ]) {
      assert.ok(toolNames.has(expected), `Missing MCP tool: ${expected}`);
    }

    const resources = await mcp.listResources();
    assert.ok(resources.some((r) => r.uri === "chronodag://policies"));
    const polRes = await mcp.readResource("chronodag://policies");
    assert.ok(JSON.stringify(polRes).includes("deepseek"));

    // Call all 8 native MCP tools end-to-end
    const inspectRes = await mcp.inspect({ capsule_path: AUTH_CAPSULE });
    assert.equal(inspectRes.data.id, "auth-jwt-regression");

    const xrayRes = await mcp.xray({ capsule_path: KV_CAPSULE, backend: "deepseek" });
    assert.equal(xrayRes.data.backend, "deepseek");

    const compileRes = await mcp.compile({
      capsule_path: KV_CAPSULE,
      opt_level: "O1",
      backend: "deepseek",
    });
    assert.ok(compileRes.data.savingsPct > 50);

    const bisectRes = await mcp.bisect({ capsule_path: AUTH_CAPSULE });
    assert.equal(bisectRes.data.culpritStep, 19);

    const diffRes = await mcp.diff({
      capsule_path: AUTH_CAPSULE,
      branch_a: "main",
      branch_b: "fix/enforce-30s-skew",
    });
    assert.ok(Array.isArray(diffRes.data.fsDiffs));

    const firstNodeId = inspectRes.data.timeline[0].id;
    const forkRes = await mcp.fork({
      capsule_path: AUTH_CAPSULE,
      from_node_id: firstNodeId,
      new_branch: "mcp/js-fork",
      mutation_kind: "prompt_edit",
      target: "system",
      after: "Enforce strict JWT clock skew",
      output_path: forkOut,
    });
    assert.equal(forkRes.data.branch.name, "mcp/js-fork");
    assert.ok(fs.existsSync(forkOut));

    const snapRes = await mcp.snapshot({ dir: snapDirA, compare_dir: snapDirB });
    assert.equal(snapRes.data.fileCount, 1);
    assert.equal(snapRes.data.diffs.length, 1);

    const demoRes = await mcp.demo({ output_dir: demoOut });
    assert.equal(demoRes.data.count, 3);
  } finally {
    await mcp.close();
    await fsp.rm(tmpDir, { recursive: true, force: true });
  }
});
