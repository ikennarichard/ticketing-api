import type { ApiResult, ResultStatus } from "./types";

export type Tone = "ok" | "muted" | "alert";

const phrases: Record<string, string> = {
  seat_taken: "Seat taken",
  hold_expired: "Hold expired",
  hold_confirmed: "Already confirmed",
  forbidden: "Not your hold",
  not_found: "Not found",
  request_in_progress: "Earlier attempt still running, try again",
  idempotency_key_reused: "Key already used for a different request",
  invalid_request: "Invalid request",
  network_error: "API unreachable",
  aborted: "Cancelled",
};

export function describe(result: ApiResult<unknown>): string {
  if (result.ok) return String(result.status);
  const phrase = phrases[result.error.code] ?? result.error.message;
  return `${phrase} (${result.status})`;
}

export function toneOf(status: ResultStatus): Tone {
  if (typeof status !== "number") return status === "aborted" ? "muted" : "alert";
  if (status >= 500) return "alert";
  if (status >= 400) return "muted";
  return "ok";
}
