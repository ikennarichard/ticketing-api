import type { ApiError, ApiResult, HttpMethod } from "./types";
import { recordRequest } from "../state/requestLog";
import { observeServerDate } from "../state/clock";

const basePath = "/api";

export interface CallOptions {
  userId?: string;
  idempotencyKey?: string;
  body?: unknown;
  signal?: AbortSignal;
  background?: boolean;
}

export async function call<T>(
  method: HttpMethod,
  path: string,
  options: CallOptions = {},
): Promise<ApiResult<T>> {
  const sentAt = Date.now();
  const startedAt = performance.now();
  let result: ApiResult<T>;
  try {
    const response = await fetch(basePath + path, {
      method,
      headers: buildHeaders(options),
      body: options.body === undefined ? undefined : JSON.stringify(options.body),
      signal: options.signal,
    });
    const ms = performance.now() - startedAt;
    observeServerDate(response.headers.get("Date"), sentAt, Date.now());
    result = await readResponse<T>(response, ms);
  } catch (err) {
    result = failure(err, performance.now() - startedAt);
  }

  recordRequest({
    at: sentAt,
    method,
    path,
    userId: options.userId,
    idempotencyKey: options.idempotencyKey,
    status: result.status,
    errorCode: result.ok ? undefined : result.error.code,
    replayed: result.replayed,
    requestId: result.requestId,
    ms: result.ms,
    background: options.background ?? false,
  });
  return result;
}

function buildHeaders(options: CallOptions): Record<string, string> {
  const headers: Record<string, string> = {};
  if (options.userId) headers["X-User-ID"] = options.userId;
  if (options.idempotencyKey) headers["Idempotency-Key"] = options.idempotencyKey;
  if (options.body !== undefined) headers["Content-Type"] = "application/json";
  return headers;
}

async function readResponse<T>(response: Response, ms: number): Promise<ApiResult<T>> {
  const raw = await response.text();
  const parsed = raw === "" ? undefined : parseJSON(raw);
  const meta = {
    status: response.status,
    ms,
    raw,
    replayed: response.headers.get("Idempotent-Replayed") === "true",
    requestId: response.headers.get("X-Request-ID") ?? undefined,
  };
  if (response.ok) return { ok: true, data: parsed as T, ...meta };
  return { ok: false, error: toApiError(parsed, response), ...meta };
}

function parseJSON(raw: string): unknown {
  try {
    return JSON.parse(raw);
  } catch {
    return undefined;
  }
}

function toApiError(parsed: unknown, response: Response): ApiError {
  if (isErrorBody(parsed)) return parsed.error;
  return { code: `http_${response.status}`, message: response.statusText || "unexpected response" };
}

function isErrorBody(value: unknown): value is { error: ApiError } {
  if (typeof value !== "object" || value === null || !("error" in value)) return false;
  const error = (value as { error: unknown }).error;
  return typeof error === "object" && error !== null && "code" in error && "message" in error;
}

function failure<T>(err: unknown, ms: number): ApiResult<T> {
  const aborted = err instanceof DOMException && err.name === "AbortError";
  const status = aborted ? "aborted" : "network_error";
  return {
    ok: false,
    status,
    error: { code: status, message: err instanceof Error ? err.message : String(err) },
    ms,
    raw: "",
    replayed: false,
  };
}
