/**
 * @chronodag/sdk — Zero-dependency Universal JS/TS SDK for ChronoDAG.
 *
 * Exports:
 *  - findChronoDAGBinary
 *  - ChronoDAGClient          (native Go CLI wrapper)
 *  - createFetchInterceptor   (transparent fetch wrapper for OpenAI / Anthropic / Gemini / DeepSeek)
 *  - ChronoDAGProxySession    (managed record / replay / fork transparent HTTP/SSE proxy session)
 *  - ChronoDAGMCPClient       (stdio JSON-RPC 2.0 MCP client driving `chronodag mcp-serve`)
 *  - ChronoDAGWasm            (Node.js & Browser offline loader for `chronodag.wasm`)
 */

import { execFile, spawn } from "node:child_process";
import fs from "node:fs";
import fsp from "node:fs/promises";
import net from "node:net";
import path from "node:path";
import { fileURLToPath } from "node:url";
import vm from "node:vm";

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);

export const DEFAULT_UPSTREAM_HOSTS = Object.freeze({
  openai: "api.openai.com",
  anthropic: "api.anthropic.com",
  gemini: "generativelanguage.googleapis.com",
  deepseek: "api.deepseek.com",
});

export const SUPPORTED_BACKENDS = Object.freeze([
  "anthropic",
  "openai",
  "gemini",
  "deepseek",
  "vllm",
]);

/**
 * Error thrown when a `chronodag` CLI invocation exits non-zero.
 */
export class ChronoDAGCLIError extends Error {
  constructor(args, exitCode, stdout, stderr) {
    super(
      `chronodag command failed (exit=${exitCode}): ${args.join(" ")}\nstderr: ${stderr.trim()}\nstdout: ${stdout.trim()}`
    );
    this.name = "ChronoDAGCLIError";
    this.args = args;
    this.exitCode = exitCode;
    this.stdout = stdout;
    this.stderr = stderr;
  }
}

/**
 * Locate the compiled `chronodag` / `chronodag.exe` binary.
 */
export function findChronoDAGBinary(explicitPath = "") {
  const candidates = [];
  if (explicitPath) {
    candidates.push(path.resolve(explicitPath));
  }
  if (process.env.CHRONODAG_BIN) {
    candidates.push(path.resolve(process.env.CHRONODAG_BIN));
  }

  const exeNames =
    process.platform === "win32"
      ? ["chronodag.exe", "chronodag"]
      : ["chronodag", "chronodag.exe"];

  const repoRoot = path.resolve(__dirname, "..", "..", "..");
  for (const base of [repoRoot, process.cwd()]) {
    for (const name of exeNames) {
      candidates.push(path.join(base, "bin", name));
    }
  }

  for (const candidate of candidates) {
    try {
      if (fs.statSync(candidate).isFile()) {
        return candidate;
      }
    } catch {
      // continue searching
    }
  }

  // Fallback to PATH lookup
  const pathEnv = process.env.PATH || "";
  for (const dir of pathEnv.split(path.delimiter)) {
    if (!dir) continue;
    for (const name of exeNames) {
      const full = path.join(dir, name);
      try {
        if (fs.statSync(full).isFile()) {
          return full;
        }
      } catch {
        // continue
      }
    }
  }

  throw new Error(
    "Could not locate `chronodag` binary. Build it via `scripts/build.ps1` or set CHRONODAG_BIN."
  );
}

function extractJsonPayload(text) {
  const trimmed = String(text || "").trim();
  if (!trimmed) return {};
  try {
    return JSON.parse(trimmed);
  } catch {
    for (let i = 0; i < trimmed.length; i += 1) {
      const ch = trimmed[i];
      if (ch === "{" || ch === "[") {
        try {
          return JSON.parse(trimmed.slice(i));
        } catch {
          // keep scanning
        }
      }
    }
    throw new SyntaxError(`Unable to parse JSON from chronodag CLI stdout: ${trimmed.slice(0, 200)}`);
  }
}

function allocateFreePort(host = "127.0.0.1") {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.unref();
    server.on("error", reject);
    server.listen(0, host, () => {
      const addr = server.address();
      const port = typeof addr === "object" && addr ? addr.port : 0;
      server.close((err) => (err ? reject(err) : resolve(port)));
    });
  });
}

function waitForTcpPort(host, port, timeoutMs = 10000) {
  const deadline = Date.now() + timeoutMs;
  return new Promise((resolve, reject) => {
    const attempt = () => {
      const sock = net.createConnection({ host, port });
      sock.once("connect", () => {
        sock.destroy();
        resolve();
      });
      sock.once("error", (err) => {
        sock.destroy();
        if (Date.now() >= deadline) {
          reject(new Error(`Timed out waiting for ChronoDAG proxy on ${host}:${port}: ${err.message}`));
          return;
        }
        setTimeout(attempt, 40);
      });
    };
    attempt();
  });
}

/**
 * Native Go CLI wrapper for ChronoDAG subcommands.
 */
export class ChronoDAGClient {
  constructor(options = {}) {
    this.binaryPath = findChronoDAGBinary(options.binaryPath || "");
    this.defaultCwd = options.cwd || undefined;
    this.defaultTimeoutMs = options.timeoutMs ?? 60000;
  }

  run(args, options = {}) {
    const {
      cwd = this.defaultCwd,
      timeoutMs = this.defaultTimeoutMs,
      parseJson = false,
      env = undefined,
    } = options;

    return new Promise((resolve, reject) => {
      execFile(
        this.binaryPath,
        args.map(String),
        {
          cwd,
          timeout: timeoutMs,
          maxBuffer: 64 * 1024 * 1024,
          env: env ? { ...process.env, ...env } : process.env,
          windowsHide: true,
        },
        (err, stdout, stderr) => {
          if (err) {
            const code = typeof err.code === "number" ? err.code : 1;
            reject(new ChronoDAGCLIError(args, code, String(stdout || ""), String(stderr || err.message)));
            return;
          }
          if (parseJson) {
            try {
              resolve(extractJsonPayload(stdout));
            } catch (parseErr) {
              reject(parseErr);
            }
            return;
          }
          resolve({ stdout: String(stdout || ""), stderr: String(stderr || "") });
        }
      );
    });
  }

  async demo({ outDir = "", asJson = true } = {}) {
    const args = ["demo"];
    if (outDir) args.push("-out", outDir);
    if (asJson) args.push("-json");
    return this.run(args, { parseJson: asJson });
  }

  async xray(capsulePath, { branch = "", backend = "anthropic", asJson = true } = {}) {
    const args = ["xray", "-backend", backend];
    if (branch) args.push("-branch", branch);
    if (asJson) args.push("-json");
    args.push(capsulePath);
    return this.run(args, { parseJson: asJson });
  }

  async compile(capsulePath, { optLevel = "O2", branch = "", backend = "anthropic", asJson = true } = {}) {
    const clean = String(optLevel).toUpperCase().replace(/^-+/, "");
    const flag = clean.startsWith("O") ? `-${clean}` : `-O${clean}`;
    const args = ["compile", flag, "-backend", backend];
    if (branch) args.push("-branch", branch);
    if (asJson) args.push("-json");
    args.push(capsulePath);
    return this.run(args, { parseJson: asJson });
  }

  async bisect(capsulePath, { branch = "", command = "", asJson = true } = {}) {
    const args = ["bisect"];
    if (branch) args.push("-branch", branch);
    if (command) args.push("-cmd", command);
    if (asJson) args.push("-json");
    args.push(capsulePath);
    return this.run(args, { parseJson: asJson });
  }

  async diff(capsulePath, { from = "", to = "", asJson = true } = {}) {
    const args = ["diff"];
    if (from) args.push("-from", from);
    if (to) args.push("-to", to);
    if (asJson) args.push("-json");
    args.push(capsulePath);
    return this.run(args, { parseJson: asJson });
  }

  async fork(capsulePath, { fromNode, newBranch, mutation = null, outPath = "", asJson = true } = {}) {
    const args = ["fork", "-from", fromNode, "-branch", newBranch];
    if (mutation) {
      args.push("-mutation", typeof mutation === "string" ? mutation : JSON.stringify(mutation));
    }
    if (outPath) args.push("-out", outPath);
    if (asJson) args.push("-json");
    args.push(capsulePath);
    return this.run(args, { parseJson: asJson });
  }

  async install(host, { dryRun = false, print = false, binary = "", configDir = "" } = {}) {
    const args = ["install"];
    if (dryRun) args.push("--dry-run");
    if (print) args.push("--print");
    if (binary) args.push("--binary", binary);
    if (configDir) args.push("--config-dir", configDir);
    args.push(host);
    return this.run(args, { parseJson: false });
  }

  async uninstall(host, { dryRun = false, configDir = "" } = {}) {
    const args = ["uninstall"];
    if (dryRun) args.push("--dry-run");
    if (configDir) args.push("--config-dir", configDir);
    args.push(host);
    return this.run(args, { parseJson: false });
  }
}

function inferProviderFromHost(hostname, pathname = "") {
  const host = String(hostname || "").toLowerCase();
  if (host.includes("deepseek")) return "deepseek";
  if (host.includes("anthropic")) return "anthropic";
  if (host.includes("generativelanguage.googleapis.com") || pathname.includes(":generateContent")) {
    return "gemini";
  }
  if (host.includes("openai")) return "openai";
  if (pathname.includes("/messages")) return "anthropic";
  if (pathname.includes("/chat/completions")) return "openai";
  return "";
}

/**
 * Create a zero-dependency transparent `fetch` interceptor that routes OpenAI, Anthropic,
 * Gemini, and DeepSeek requests through a local ChronoDAG HTTP/SSE proxy.
 */
export function createFetchInterceptor(options = {}) {
  const {
    proxyUrl,
    mode = "record",
    branch = "main",
    provider = "",
    upstreamHosts = Object.values(DEFAULT_UPSTREAM_HOSTS),
    interceptAll = false,
    extraHeaders = {},
    baseFetch = globalThis.fetch,
  } = options;

  if (!proxyUrl) {
    throw new Error("createFetchInterceptor requires a non-empty `proxyUrl`.");
  }
  if (typeof baseFetch !== "function") {
    throw new Error("No `fetch` implementation available in this runtime.");
  }

  const proxyOrigin = new URL(proxyUrl);
  const hostSet = new Set(upstreamHosts.map((h) => String(h).toLowerCase()));

  const interceptedFetch = async function chronoDAGFetch(input, init = undefined) {
    const isRequestObj = typeof Request !== "undefined" && input instanceof Request;
    const rawUrl = isRequestObj ? input.url : String(input);
    const parsed = new URL(rawUrl, proxyOrigin);

    const hostLower = parsed.hostname.toLowerCase();
    const isAlreadyProxy = parsed.origin === proxyOrigin.origin;
    const shouldRewrite = interceptAll || isAlreadyProxy || hostSet.has(hostLower);

    if (!shouldRewrite) {
      return baseFetch(input, init);
    }

    const detectedProvider = provider || inferProviderFromHost(hostLower, parsed.pathname) || "openai";
    const targetUrl = new URL(parsed.pathname + parsed.search, proxyOrigin);

    const headers = new Headers(isRequestObj ? input.headers : undefined);
    if (init && init.headers) {
      new Headers(init.headers).forEach((v, k) => headers.set(k, v));
    }
    headers.set("X-ChronoDAG-Provider", detectedProvider);
    headers.set("X-ChronoDAG-Mode", mode);
    headers.set("X-ChronoDAG-Branch", branch);
    if (!isAlreadyProxy) {
      headers.set("X-ChronoDAG-Upstream", parsed.origin);
    }
    for (const [k, v] of Object.entries(extraHeaders)) {
      headers.set(k, String(v));
    }

    if (isRequestObj) {
      const clonedInit = {
        method: init?.method ?? input.method,
        headers,
        body: init?.body !== undefined ? init.body : input.body,
        signal: init?.signal ?? input.signal,
      };
      if (clonedInit.body != null && clonedInit.method !== "GET" && clonedInit.method !== "HEAD") {
        clonedInit.duplex = "half";
      }
      return baseFetch(targetUrl.toString(), clonedInit);
    }

    return baseFetch(targetUrl.toString(), { ...(init || {}), headers });
  };

  let previousGlobalFetch = null;
  interceptedFetch.installGlobal = () => {
    if (previousGlobalFetch === null) {
      previousGlobalFetch = globalThis.fetch;
      globalThis.fetch = interceptedFetch;
    }
    return interceptedFetch;
  };
  interceptedFetch.restoreGlobal = () => {
    if (previousGlobalFetch !== null) {
      globalThis.fetch = previousGlobalFetch;
      previousGlobalFetch = null;
    }
  };
  interceptedFetch.proxyUrl = proxyOrigin.origin;

  return interceptedFetch;
}

/**
 * Managed ChronoDAG HTTP/SSE transparent proxy session (record / replay / fork).
 */
export class ChronoDAGProxySession {
  constructor(options = {}) {
    this.capsulePath = options.capsulePath ? path.resolve(options.capsulePath) : "";
    this.mode = options.mode || "record";
    this.branch = options.branch || "main";
    this.upstreamUrl = options.upstreamUrl ? options.upstreamUrl.replace(/\/+$/, "") : "";
    this.host = options.host || "127.0.0.1";
    this.port = options.port || 0;
    this.workspace = options.workspace ? path.resolve(options.workspace) : "";
    this.fromNode = options.fromNode || "";
    this.mutation = options.mutation || null;
    this.binaryPath = options.binaryPath || "";
    this.client = new ChronoDAGClient({ binaryPath: this.binaryPath });
    this._proc = null;
    this.proxyUrl = "";
    this.fetch = null;
  }

  async start() {
    if (this._proc) return this;
    if (!this.port || this.port <= 0) {
      this.port = await allocateFreePort(this.host);
    }
    const listenAddr = `${this.host}:${this.port}`;

    let args;
    if (this.mode === "replay") {
      if (!this.capsulePath) {
        throw new Error("ChronoDAGProxySession in replay mode requires `capsulePath`.");
      }
      args = ["replay", "-listen", listenAddr, "-branch", this.branch, this.capsulePath];
    } else {
      args = ["serve", "-mode", this.mode, "-listen", listenAddr, "-branch", this.branch];
      if (this.capsulePath) {
        await fsp.mkdir(path.dirname(this.capsulePath), { recursive: true });
        args.push("-out", this.capsulePath);
      }
      if (this.upstreamUrl) args.push("-upstream", this.upstreamUrl);
      if (this.workspace) args.push("-workspace", this.workspace);
      if (this.fromNode) args.push("-from", this.fromNode);
      if (this.mutation) {
        args.push(
          "-mutation",
          typeof this.mutation === "string" ? this.mutation : JSON.stringify(this.mutation)
        );
      }
    }

    this._proc = spawn(this.client.binaryPath, args, {
      cwd: this.workspace || undefined,
      stdio: ["ignore", "pipe", "pipe"],
      windowsHide: true,
    });

    let stderrBuf = "";
    this._proc.stderr.on("data", (chunk) => {
      stderrBuf += chunk.toString("utf8");
    });

    try {
      await waitForTcpPort(this.host, this.port, 10000);
    } catch (err) {
      this._proc.kill();
      this._proc = null;
      throw new Error(`${err.message}\nstderr: ${stderrBuf}`);
    }

    this.proxyUrl = `http://${listenAddr}`;
    this.fetch = createFetchInterceptor({
      proxyUrl: this.proxyUrl,
      mode: this.mode,
      branch: this.branch,
      interceptAll: true,
    });
    return this;
  }

  clientOptions(provider = "openai", apiKey = "cdag-local-key") {
    if (!this.proxyUrl) {
      throw new Error("Call `await session.start()` before reading `clientOptions()`.");
    }
    const p = String(provider).toLowerCase();
    if (p === "anthropic") {
      return {
        baseURL: this.proxyUrl,
        apiKey,
        fetch: this.fetch,
        defaultHeaders: { "X-ChronoDAG-Provider": "anthropic", "X-ChronoDAG-Branch": this.branch },
      };
    }
    if (p === "deepseek") {
      return {
        baseURL: `${this.proxyUrl}/v1`,
        apiKey,
        fetch: this.fetch,
        defaultHeaders: { "X-ChronoDAG-Provider": "deepseek", "X-ChronoDAG-Branch": this.branch },
      };
    }
    if (p === "gemini") {
      return {
        baseURL: this.proxyUrl,
        apiKey,
        fetch: this.fetch,
      };
    }
    return {
      baseURL: `${this.proxyUrl}/v1`,
      apiKey,
      fetch: this.fetch,
      defaultHeaders: { "X-ChronoDAG-Provider": "openai", "X-ChronoDAG-Branch": this.branch },
    };
  }

  async close() {
    if (!this._proc) return;
    const proc = this._proc;
    this._proc = null;

    if (this.proxyUrl) {
      try {
        await globalThis.fetch(`${this.proxyUrl}/__chronodag/shutdown`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: "{}",
        });
      } catch {
        // fallback to signal
      }
    }

    await new Promise((resolve) => {
      let settled = false;
      const done = () => {
        if (!settled) {
          settled = true;
          resolve();
        }
      };
      proc.once("exit", done);
      setTimeout(() => {
        if (!settled) {
          try {
            proc.kill();
          } catch {
            // ignore
          }
          done();
        }
      }, 3000);
    });
  }

  async [Symbol.asyncDispose]() {
    await this.close();
  }
}

/**
 * Stdio JSON-RPC 2.0 MCP Client driving `chronodag mcp-serve` and all 8 native tools.
 */
export class ChronoDAGMCPClient {
  constructor(options = {}) {
    this.binaryPath = findChronoDAGBinary(options.binaryPath || "");
    this.protocolVersion = options.protocolVersion || "2024-11-05";
    this.clientInfo = options.clientInfo || { name: "@chronodag/sdk", version: "0.2.0" };
    this.requestTimeoutMs = options.requestTimeoutMs ?? 30000;
    this._proc = null;
    this._nextId = 1;
    this._pending = new Map();
    this._stdoutBuffer = "";
    this._stderrLog = "";
    this.serverInfo = null;
  }

  async connect() {
    if (this._proc) return this.serverInfo;

    this._proc = spawn(this.binaryPath, ["mcp-serve"], {
      stdio: ["pipe", "pipe", "pipe"],
      windowsHide: true,
    });

    this._proc.stdout.setEncoding("utf8");
    this._proc.stdout.on("data", (chunk) => this._onStdoutData(chunk));
    this._proc.stderr.setEncoding("utf8");
    this._proc.stderr.on("data", (chunk) => {
      this._stderrLog += chunk;
    });
    this._proc.once("exit", (code) => {
      for (const [, entry] of this._pending) {
        clearTimeout(entry.timer);
        entry.reject(
          new Error(`chronodag mcp-serve exited prematurely (code=${code}): ${this._stderrLog.trim()}`)
        );
      }
      this._pending.clear();
      this._proc = null;
    });

    const initResult = await this.request("initialize", {
      protocolVersion: this.protocolVersion,
      capabilities: {},
      clientInfo: this.clientInfo,
    });
    this.serverInfo = initResult;
    this.notify("notifications/initialized", {});
    return initResult;
  }

  _onStdoutData(chunk) {
    this._stdoutBuffer += chunk;
    let nlIdx;
    while ((nlIdx = this._stdoutBuffer.indexOf("\n")) !== -1) {
      const line = this._stdoutBuffer.slice(0, nlIdx).trim();
      this._stdoutBuffer = this._stdoutBuffer.slice(nlIdx + 1);
      if (!line) continue;

      let msg;
      try {
        msg = JSON.parse(line);
      } catch {
        continue;
      }

      if (msg && Object.prototype.hasOwnProperty.call(msg, "id") && this._pending.has(msg.id)) {
        const entry = this._pending.get(msg.id);
        this._pending.delete(msg.id);
        clearTimeout(entry.timer);
        if (msg.error) {
          const err = new Error(`MCP JSON-RPC error (${msg.error.code}): ${msg.error.message}`);
          err.code = msg.error.code;
          err.data = msg.error.data;
          entry.reject(err);
        } else {
          entry.resolve(msg.result);
        }
      }
    }
  }

  notify(method, params = {}) {
    if (!this._proc || !this._proc.stdin.writable) {
      throw new Error("ChronoDAGMCPClient is not connected.");
    }
    const frame = JSON.stringify({ jsonrpc: "2.0", method, params }) + "\n";
    this._proc.stdin.write(frame, "utf8");
  }

  request(method, params = {}) {
    if (!this._proc || !this._proc.stdin.writable) {
      return Promise.reject(new Error("ChronoDAGMCPClient is not connected."));
    }
    const id = this._nextId++;
    const frame = JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n";

    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this._pending.delete(id);
        reject(new Error(`MCP request '${method}' timed out after ${this.requestTimeoutMs}ms`));
      }, this.requestTimeoutMs);

      this._pending.set(id, { resolve, reject, timer });
      this._proc.stdin.write(frame, "utf8");
    });
  }

  async ping() {
    return this.request("ping", {});
  }

  async listTools() {
    const res = await this.request("tools/list", {});
    return res.tools || [];
  }

  async listResources() {
    const res = await this.request("resources/list", {});
    return res.resources || [];
  }

  async readResource(uri) {
    return this.request("resources/read", { uri });
  }

  async callTool(name, args = {}) {
    const res = await this.request("tools/call", { name, arguments: args });
    if (res && res.isError) {
      const msg = (res.content || []).map((c) => c.text || "").join("\n") || `MCP tool ${name} failed`;
      throw new Error(msg);
    }
    // Extract structured JSON payload when tool returns JSON text content
    let parsed = null;
    if (res && res.structuredContent !== undefined) {
      parsed = res.structuredContent;
    } else if (res && Array.isArray(res.content)) {
      const textItem = res.content.find((c) => c && c.type === "text" && typeof c.text === "string");
      if (textItem) {
        try {
          parsed = JSON.parse(textItem.text);
        } catch {
          parsed = textItem.text;
        }
      }
    }
    return { raw: res, data: parsed };
  }

  // Typed convenience wrappers for all 8 native ChronoDAG MCP tools
  xray(args) {
    return this.callTool("chronodag_xray", args);
  }
  compile(args) {
    return this.callTool("chronodag_compile", args);
  }
  bisect(args) {
    return this.callTool("chronodag_bisect", args);
  }
  fork(args) {
    return this.callTool("chronodag_fork", args);
  }
  diff(args) {
    return this.callTool("chronodag_diff", args);
  }
  inspect(args) {
    return this.callTool("chronodag_inspect", args);
  }
  snapshot(args) {
    return this.callTool("chronodag_snapshot", args);
  }
  demo(args = {}) {
    return this.callTool("chronodag_demo", args);
  }

  async close() {
    if (!this._proc) return;
    const proc = this._proc;
    this._proc = null;
    try {
      proc.stdin.end();
    } catch {
      // ignore
    }
    await new Promise((resolve) => {
      let done = false;
      const finish = () => {
        if (!done) {
          done = true;
          resolve();
        }
      };
      proc.once("exit", finish);
      setTimeout(() => {
        if (!done) {
          try {
            proc.kill();
          } catch {
            // ignore
          }
          finish();
        }
      }, 2000);
    });
  }

  async [Symbol.asyncDispose]() {
    await this.close();
  }
}

/**
 * Offline loader for `chronodag.wasm` supporting both Node.js and Browsers.
 */
export class ChronoDAGWasm {
  constructor(bridge) {
    this._bridge = bridge;
  }

  static async load(options = {}) {
    const repoWasmDir = path.resolve(__dirname, "..", "..", "..", "web", "public", "wasm");
    const wasmPath = options.wasmPath || path.join(repoWasmDir, "chronodag.wasm");
    const wasmExecPath = options.wasmExecPath || path.join(repoWasmDir, "wasm_exec.js");

    if (!globalThis.ChronoDAG) {
      if (typeof globalThis.Go !== "function") {
        const execSource = await fsp.readFile(wasmExecPath, "utf8");
        vm.runInThisContext(execSource, { filename: wasmExecPath });
      }
      const go = new globalThis.Go();
      const wasmBytes = await fsp.readFile(wasmPath);
      const { instance } = await WebAssembly.instantiate(wasmBytes, go.importObject);
      // Do not await go.run(instance); it stays alive serving synchronous JS callbacks
      void go.run(instance);

      const deadline = Date.now() + 5000;
      while (!globalThis.ChronoDAG && Date.now() < deadline) {
        await new Promise((r) => setTimeout(r, 10));
      }
      if (!globalThis.ChronoDAG) {
        throw new Error("Timed out waiting for `globalThis.ChronoDAG` WASM exports.");
      }
    }

    return new ChronoDAGWasm(globalThis.ChronoDAG);
  }

  _invoke(method, ...args) {
    if (typeof this._bridge[method] !== "function") {
      throw new Error(`WASM bridge method '${method}' is unavailable.`);
    }
    const raw = this._bridge[method](...args);
    const parsed = typeof raw === "string" ? JSON.parse(raw) : raw;
    if (!parsed || parsed.ok !== true) {
      throw new Error(parsed?.error || `WASM call '${method}' failed.`);
    }
    return parsed.data;
  }

  loadCapsule(base64OrBuffer) {
    const b64 = Buffer.isBuffer(base64OrBuffer) || base64OrBuffer instanceof Uint8Array
      ? Buffer.from(base64OrBuffer).toString("base64")
      : String(base64OrBuffer);
    return this._invoke("loadCapsule", b64);
  }

  async loadCapsuleFile(filePath) {
    const bytes = await fsp.readFile(filePath);
    return this.loadCapsule(bytes);
  }

  getDAG(capsuleId) {
    return this._invoke("getDAG", capsuleId);
  }

  diffFS(capsuleId, nodeA, nodeB) {
    return this._invoke("diffFS", capsuleId, nodeA, nodeB);
  }

  analyzeKVCache(capsuleId, branch = "main", backend = "anthropic") {
    return this._invoke("analyzeKVCache", capsuleId, branch, backend);
  }

  compileContext(capsuleId, branch = "main", optLevel = "O2", backend = "anthropic") {
    return this._invoke("compileContext", capsuleId, branch, optLevel, backend);
  }

  runCausalBisect(capsuleId, failedBranch = "") {
    return this._invoke("runCausalBisect", capsuleId, failedBranch);
  }

  forkBranch(capsuleId, fromNodeId, newBranchName, mutation = null) {
    const mutStr = mutation
      ? typeof mutation === "string"
        ? mutation
        : JSON.stringify(mutation)
      : "";
    return this._invoke("forkBranch", capsuleId, fromNodeId, newBranchName, mutStr);
  }
}
