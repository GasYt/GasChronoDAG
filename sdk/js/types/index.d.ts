export type BackendPolicyName = "anthropic" | "openai" | "gemini" | "deepseek" | "vllm";
export type OptimizationLevel = "O0" | "O1" | "O2" | "O3";
export type ProxyMode = "record" | "replay" | "fork";
export type HostTarget =
  | "antigravity"
  | "claude-code"
  | "claude-desktop"
  | "codex"
  | "cursor"
  | "windsurf"
  | "cline"
  | "deepseek"
  | "hermes"
  | "generic"
  | "all";

export interface MutationSpec {
  kind: "prompt_edit" | "tool_override" | "model_switch" | "context_compile";
  target: string;
  before?: string;
  after: string;
  note?: string;
}

export interface ClientRunOptions {
  cwd?: string;
  timeoutMs?: number;
  parseJson?: boolean;
  env?: Record<string, string>;
}

export interface FetchInterceptorOptions {
  proxyUrl: string;
  mode?: ProxyMode;
  branch?: string;
  provider?: BackendPolicyName | string;
  upstreamHosts?: string[];
  interceptAll?: boolean;
  extraHeaders?: Record<string, string>;
  baseFetch?: typeof fetch;
}

export interface InterceptedFetch {
  (input: RequestInfo | URL, init?: RequestInit): Promise<Response>;
  installGlobal(): InterceptedFetch;
  restoreGlobal(): void;
  readonly proxyUrl: string;
}

export interface ProxySessionOptions {
  capsulePath?: string;
  mode?: ProxyMode;
  branch?: string;
  upstreamUrl?: string;
  host?: string;
  port?: number;
  workspace?: string;
  fromNode?: string;
  mutation?: MutationSpec | string | null;
  binaryPath?: string;
}

export interface MCPClientOptions {
  binaryPath?: string;
  protocolVersion?: string;
  clientInfo?: { name: string; version: string };
  requestTimeoutMs?: number;
}

export interface MCPToolCallResult<T = unknown> {
  raw: {
    content?: Array<{ type: string; text?: string }>;
    structuredContent?: T;
    isError?: boolean;
  };
  data: T;
}

export interface WasmLoadOptions {
  wasmPath?: string;
  wasmExecPath?: string;
}

export declare const DEFAULT_UPSTREAM_HOSTS: Readonly<{
  openai: string;
  anthropic: string;
  gemini: string;
  deepseek: string;
}>;

export declare const SUPPORTED_BACKENDS: readonly BackendPolicyName[];

export declare class ChronoDAGCLIError extends Error {
  readonly args: string[];
  readonly exitCode: number;
  readonly stdout: string;
  readonly stderr: string;
  constructor(args: string[], exitCode: number, stdout: string, stderr: string);
}

export declare function findChronoDAGBinary(explicitPath?: string): string;

export declare function createFetchInterceptor(options: FetchInterceptorOptions): InterceptedFetch;

export declare class ChronoDAGClient {
  readonly binaryPath: string;
  constructor(options?: { binaryPath?: string; cwd?: string; timeoutMs?: number });
  run(args: string[], options?: ClientRunOptions): Promise<any>;
  demo(options?: { outDir?: string; asJson?: boolean }): Promise<any>;
  xray(
    capsulePath: string,
    options?: { branch?: string; backend?: BackendPolicyName; asJson?: boolean }
  ): Promise<any>;
  compile(
    capsulePath: string,
    options?: {
      optLevel?: OptimizationLevel;
      branch?: string;
      backend?: BackendPolicyName;
      asJson?: boolean;
    }
  ): Promise<any>;
  bisect(
    capsulePath: string,
    options?: { branch?: string; command?: string; asJson?: boolean }
  ): Promise<any>;
  diff(
    capsulePath: string,
    options?: { from?: string; to?: string; asJson?: boolean }
  ): Promise<any>;
  fork(
    capsulePath: string,
    options: {
      fromNode: string;
      newBranch: string;
      mutation?: MutationSpec | string | null;
      outPath?: string;
      asJson?: boolean;
    }
  ): Promise<any>;
  install(
    host: HostTarget,
    options?: { dryRun?: boolean; print?: boolean; binary?: string; configDir?: string }
  ): Promise<{ stdout: string; stderr: string }>;
  uninstall(
    host: HostTarget,
    options?: { dryRun?: boolean; configDir?: string }
  ): Promise<{ stdout: string; stderr: string }>;
}

export declare class ChronoDAGProxySession {
  readonly proxyUrl: string;
  readonly fetch: InterceptedFetch | null;
  readonly client: ChronoDAGClient;
  constructor(options?: ProxySessionOptions);
  start(): Promise<ChronoDAGProxySession>;
  clientOptions(
    provider?: "openai" | "anthropic" | "gemini" | "deepseek",
    apiKey?: string
  ): Record<string, unknown>;
  close(): Promise<void>;
  [Symbol.asyncDispose](): Promise<void>;
}

export declare class ChronoDAGMCPClient {
  readonly binaryPath: string;
  readonly serverInfo: Record<string, unknown> | null;
  constructor(options?: MCPClientOptions);
  connect(): Promise<Record<string, unknown>>;
  ping(): Promise<Record<string, unknown>>;
  listTools(): Promise<Array<{ name: string; description?: string; inputSchema?: Record<string, unknown> }>>;
  listResources(): Promise<Array<{ uri: string; name?: string; mimeType?: string }>>;
  readResource(uri: string): Promise<Record<string, unknown>>;
  callTool<T = unknown>(name: string, args?: Record<string, unknown>): Promise<MCPToolCallResult<T>>;
  xray(args: { capsule_path: string; branch?: string; backend?: BackendPolicyName }): Promise<MCPToolCallResult>;
  compile(args: {
    capsule_path: string;
    opt_level?: OptimizationLevel;
    branch?: string;
    backend?: BackendPolicyName;
  }): Promise<MCPToolCallResult>;
  bisect(args: { capsule_path: string; branch?: string }): Promise<MCPToolCallResult>;
  fork(args: {
    capsule_path: string;
    from_node_id: string;
    new_branch: string;
    mutation_kind?: MutationSpec["kind"];
    target?: string;
    before?: string;
    after?: string;
    note?: string;
    output_path?: string;
  }): Promise<MCPToolCallResult>;
  diff(args: {
    capsule_path: string;
    branch_a?: string;
    branch_b?: string;
    node_a?: string;
    node_b?: string;
  }): Promise<MCPToolCallResult>;
  inspect(args: {
    capsule_path: string;
    branch?: string;
    node_id?: string;
    include_files?: boolean;
  }): Promise<MCPToolCallResult>;
  snapshot(args: {
    dir: string;
    compare_dir?: string;
    include_files?: boolean;
  }): Promise<MCPToolCallResult>;
  demo(args: { output_dir: string }): Promise<MCPToolCallResult>;
  close(): Promise<void>;
  [Symbol.asyncDispose](): Promise<void>;
}

export declare class ChronoDAGWasm {
  static load(options?: WasmLoadOptions): Promise<ChronoDAGWasm>;
  loadCapsule(base64OrBuffer: string | Uint8Array): Record<string, unknown>;
  loadCapsuleFile(filePath: string): Promise<Record<string, unknown>>;
  getDAG(capsuleId: string): Record<string, unknown>;
  diffFS(capsuleId: string, nodeA: string, nodeB: string): Array<Record<string, unknown>>;
  analyzeKVCache(
    capsuleId: string,
    branch?: string,
    backend?: BackendPolicyName
  ): Record<string, unknown>;
  compileContext(
    capsuleId: string,
    branch?: string,
    optLevel?: OptimizationLevel,
    backend?: BackendPolicyName
  ): Record<string, unknown>;
  runCausalBisect(capsuleId: string, failedBranch?: string): Record<string, unknown>;
  forkBranch(
    capsuleId: string,
    fromNodeId: string,
    newBranchName: string,
    mutation?: MutationSpec | string | null
  ): Record<string, unknown>;
}
