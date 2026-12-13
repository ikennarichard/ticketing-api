import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { holdSeat, holds } from "./session";
import type { Seat } from "../api/types";

const seat: Seat = { seat_id: "A1", label: "A1", status: "available" };

function scripted(...responses: [number, string][]) {
  return vi.fn(async () => {
    const [status, body] = responses.shift()!;
    return new Response(body, { status });
  });
}

function sentKeys(fetchMock: ReturnType<typeof scripted>): string[] {
  return fetchMock.mock.calls.map((args) => {
    const init = (args as unknown as [string, RequestInit])[1];
    return (init.headers as Record<string, string>)["Idempotency-Key"]!;
  });
}

beforeEach(() => holds.clear());
afterEach(() => vi.unstubAllGlobals());

describe("holdSeat idempotency keys", () => {
  it("reuses the key when retrying after a 5xx", async () => {
    const fetchMock = scripted(
      [500, '{"error":{"code":"internal","message":"internal server error"}}'],
      [201, '{"hold_id":"h1","event_id":"e1","seat_id":"A1","expires_at":"2030-01-01T00:00:00Z"}'],
    );
    vi.stubGlobal("fetch", fetchMock);

    await holdSeat("e1", seat, "chidi");
    await holdSeat("e1", seat, "chidi");

    const [first, second] = sentKeys(fetchMock);
    expect(second).toBe(first);
    expect(holds.has("h1")).toBe(true);
  });

  it("uses a fresh key after a final 409, so a later retry is a new attempt", async () => {
    const taken = '{"error":{"code":"seat_taken","message":"seat is already taken"}}';
    const fetchMock = scripted([409, taken], [409, taken]);
    vi.stubGlobal("fetch", fetchMock);

    await holdSeat("e1", seat, "chidi");
    await holdSeat("e1", seat, "chidi");

    const [first, second] = sentKeys(fetchMock);
    expect(second).not.toBe(first);
  });

  it("ignores a second click while the first request is in flight", async () => {
    const fetchMock = scripted([
      201,
      '{"hold_id":"h2","event_id":"e1","seat_id":"A1","expires_at":"2030-01-01T00:00:00Z"}',
    ]);
    vi.stubGlobal("fetch", fetchMock);

    await Promise.all([holdSeat("e1", seat, "chidi"), holdSeat("e1", seat, "chidi")]);

    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});
