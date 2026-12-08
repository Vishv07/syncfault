/** Zero-dependency TypeScript client for the SyncFault local HTTP API (`syncfault serve`). */

export interface RunRequest {
  adapter?: string;
  scenario_name?: string;
  scenario_yaml?: string;
  seed?: number;
  sync_cmd?: string;
}

export interface RunResult {
  run_id: string;
  adapter: string;
  target_version?: string;
  scenario: string;
  recipe: string;
  fault: string;
  seed: number;
  verdict: "CLEAN" | "STALL" | "DUPLICATE" | "WRONG_BYTES" | "DATA_LOSS";
  exit_code: number;
  reason: string;
  flags: string[];
  duration_ms: number;
}

export interface VerifyRequest {
  policy?: "default" | "lww" | "conflict_copy";
  converged?: boolean;
  entries: Array<Record<string, unknown>>;
  side_a: Record<string, string>;
  side_b: Record<string, string>;
  remote?: Record<string, string>;
}

export interface VerifyResult {
  verdict: RunResult["verdict"];
  exit_code: number;
  reason: string;
  flags: string[];
}

export interface CatalogResult {
  recipes: string[];
  faults: string[];
  adapters: string[];
  scenarios: string[];
  verdicts: string[];
  cmd_enabled: boolean;
}

export class SyncFaultClient {
  private readonly baseURL: string;

  constructor(baseURL = "http://127.0.0.1:8475") {
    this.baseURL = baseURL.replace(/\/+$/, "");
  }

  private async request<T>(method: string, path: string, body?: unknown): Promise<T> {
    const resp = await fetch(`${this.baseURL}${path}`, {
      method,
      headers: body !== undefined ? { "Content-Type": "application/json" } : undefined,
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
    const data = (await resp.json()) as Record<string, unknown>;
    if (!resp.ok) {
      throw new Error(`syncfault HTTP ${resp.status}: ${String(data.error ?? resp.statusText)}`);
    }
    return data as unknown as T;
  }

  health(): Promise<{ status: string }> {
    return this.request("GET", "/v1/health");
  }

  catalog(): Promise<CatalogResult> {
    return this.request("GET", "/v1/catalog");
  }

  run(req: RunRequest): Promise<RunResult> {
    return this.request("POST", "/v1/runs", req);
  }

  verify(req: VerifyRequest): Promise<VerifyResult> {
    return this.request("POST", "/v1/verify", req);
  }

  async assertClean(req: RunRequest): Promise<RunResult> {
    const res = await this.run(req);
    if (res.verdict !== "CLEAN") {
      throw new Error(`syncfault ${res.run_id} failed: ${res.verdict} (${res.reason})`);
    }
    return res;
  }
}
