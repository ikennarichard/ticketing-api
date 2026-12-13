import { call } from "./client";
import type { Booking, Hold, Seat } from "./types";

const segment = encodeURIComponent;

export function listSeats(eventId: string, signal?: AbortSignal) {
  return call<Seat[]>("GET", `/events/${segment(eventId)}/seats`, { signal, background: true });
}

export function createHold(eventId: string, seatId: string, userId: string, idempotencyKey: string) {
  return call<Hold>("POST", `/events/${segment(eventId)}/holds`, {
    userId,
    idempotencyKey,
    body: { seat_id: seatId },
  });
}

export function confirmHold(holdId: string, userId: string, idempotencyKey: string) {
  return call<Booking>("POST", `/holds/${segment(holdId)}/confirm`, { userId, idempotencyKey });
}

export function releaseHold(holdId: string, userId: string) {
  return call<undefined>("DELETE", `/holds/${segment(holdId)}`, { userId });
}
