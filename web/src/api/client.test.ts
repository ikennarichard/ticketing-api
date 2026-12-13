import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { call } from "./client";
import { clearLog, requestLog } from "../state/requestLog";

function respond(status: number, body: string, headers: Record<string, string> = {}) {
  return vi.fn(async () => new Response(body === "" ? null : body, { status, headers }));
}

beforeEach(clearLog);
afterEach(() => vi.unstubAllGlobals());

describe("call", () => {
  it("sends the user and idempotency headers under /api", async () => {
    const fetchMock = respond(201, '{"hold_id":"h1"}');
    vi.stubGlobal("fetch", fetchMock);

    await call("POST", "/events/e1/holds", { userId: "chidi", idempotencyKey: "k1", body: { seat_id: "A1" } });

    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/events/e1/holds");
    expect(init.headers).toEqual({
      "X-User-ID": "chidi",
      "Idempotency-Key": "k1",
      "Content-Type": "application/json",
    });
    expect(init.body).toBe('{"seat_id":"A1"}');
  });

  it("returns a 409 as a result, not an exception", async () => {
    vi.stubGlobal("fetch", respond(409, '{"error":{"code":"seat_taken","message":"seat is already taken"}}'));

    const result = await call("POST", "/events/e1/holds");

    expect(result.ok).toBe(false);
    expect(result.status).toBe(409);
    if (!result.ok) expect(result.error.code).toBe("seat_taken");
  });

  it("reads the replay and request id headers", async () => {
    vi.stubGlobal(
      "fetch",
      respond(201, '{"hold_id":"h1"}', { "Idempotent-Replayed": "true", "X-Request-ID": "req-1" }),
    );

    const result = await call("POST", "/events/e1/holds");

    expect(result.replayed).toBe(true);
    expect(result.requestId).toBe("req-1");
    expect(result.raw).toBe('{"hold_id":"h1"}');
  });

  it("handles 204 with no body", async () => {
    vi.stubGlobal("fetch", respond(204, ""));

    const result = await call("DELETE", "/holds/h1");

    expect(result.ok).toBe(true);
    if (result.ok) expect(result.data).toBeUndefined();
  });

  it("falls back to an http_ code when the body is not the API error shape", async () => {
    vi.stubGlobal("fetch", respond(502, "Bad Gateway"));

    const result = await call("GET", "/events/e1/seats");

    if (!result.ok) expect(result.error.code).toBe("http_502");
  });

  it("reports network errors and aborts without throwing", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => Promise.reject(new TypeError("fetch failed"))));
    expect((await call("GET", "/x")).status).toBe("network_error");

    vi.stubGlobal("fetch", vi.fn(async () => Promise.reject(new DOMException("aborted", "AbortError"))));
    expect((await call("GET", "/x")).status).toBe("aborted");
  });

  it("records every call in the request log, newest first", async () => {
    vi.stubGlobal("fetch", respond(200, "[]"));

    await call("GET", "/first", { background: true });
    await call("GET", "/second", { userId: "yuki" });

    expect(requestLog.map((e) => e.path)).toEqual(["/second", "/first"]);
    expect(requestLog[0]).toMatchObject({ userId: "yuki", status: 200, background: false });
    expect(requestLog[1]?.background).toBe(true);
  });
});
