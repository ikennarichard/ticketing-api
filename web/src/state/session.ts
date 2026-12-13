import { reactive, ref } from "vue";
import { confirmHold, createHold, releaseHold } from "../api/endpoints";
import { describe, toneOf, type Tone } from "../api/describe";
import type { ApiResult, Booking, Hold, Seat } from "../api/types";

export interface SessionHold extends Hold {
  userId: string;
  label: string;
}

export interface SessionBooking extends Booking {
  label: string;
}

export interface Notice {
  text: string;
  tone: Tone;
}

export const users = ref(["chidi", "yuki", "amaka"]);
export const currentUser = ref("chidi");

export const holds = reactive(new Map<string, SessionHold>());
export const bookings = reactive(new Map<string, SessionBooking>());
export const pendingSeats = reactive(new Set<string>());
export const pendingHolds = reactive(new Set<string>());
export const notices = reactive(new Map<string, Notice>());

const intentKeys = new Map<string, string>();

export function addUser(name: string): void {
  const id = name.trim();
  if (id === "") return;
  if (!users.value.includes(id)) users.value.push(id);
  currentUser.value = id;
}

export function holdsOf(userId: string): SessionHold[] {
  return [...holds.values()].filter((h) => h.userId === userId);
}

export function bookingsOf(userId: string): SessionBooking[] {
  return [...bookings.values()].filter((b) => b.user_id === userId);
}

export function heldBy(seatId: string): SessionHold | undefined {
  return [...holds.values()].find((h) => h.seat_id === seatId);
}

export async function holdSeat(eventId: string, seat: Seat, userId: string): Promise<void> {
  if (pendingSeats.has(seat.seat_id)) return;
  pendingSeats.add(seat.seat_id);
  const intent = `hold:${eventId}:${seat.seat_id}:${userId}`;
  try {
    const result = await createHold(eventId, seat.seat_id, userId, keyFor(intent));
    settle(intent, result);
    if (result.ok) {
      holds.set(result.data.hold_id, { ...result.data, userId, label: seat.label });
      say(userId, `Held ${seat.label} (${result.status})`, "ok");
      return;
    }
    say(userId, `${seat.label}: ${describe(result)}`, toneOf(result.status));
  } finally {
    pendingSeats.delete(seat.seat_id);
  }
}

export async function confirm(holdId: string): Promise<void> {
  const hold = holds.get(holdId);
  if (!hold || pendingHolds.has(holdId)) return;
  pendingHolds.add(holdId);
  const intent = `confirm:${holdId}`;
  try {
    const result = await confirmHold(holdId, hold.userId, keyFor(intent));
    settle(intent, result);
    if (result.ok) {
      holds.delete(holdId);
      bookings.set(result.data.booking_id, { ...result.data, label: hold.label });
      say(hold.userId, `Booked ${hold.label} (${result.status})`, "ok");
      return;
    }
    if (holdIsGone(result.error.code)) holds.delete(holdId);
    say(hold.userId, `${hold.label}: ${describe(result)}`, toneOf(result.status));
  } finally {
    pendingHolds.delete(holdId);
  }
}

export async function release(holdId: string): Promise<void> {
  const hold = holds.get(holdId);
  if (!hold || pendingHolds.has(holdId)) return;
  pendingHolds.add(holdId);
  try {
    const result = await releaseHold(holdId, hold.userId);
    if (result.ok) {
      holds.delete(holdId);
      say(hold.userId, `Released ${hold.label} (${result.status})`, "ok");
      return;
    }
    if (holdIsGone(result.error.code)) holds.delete(holdId);
    say(hold.userId, `${hold.label}: ${describe(result)}`, toneOf(result.status));
  } finally {
    pendingHolds.delete(holdId);
  }
}

export function dismiss(holdId: string): void {
  holds.delete(holdId);
}

function holdIsGone(code: string): boolean {
  return code === "hold_expired" || code === "not_found" || code === "hold_confirmed";
}

function keyFor(intent: string): string {
  let key = intentKeys.get(intent);
  if (!key) {
    key = crypto.randomUUID();
    intentKeys.set(intent, key);
  }
  return key;
}

function settle(intent: string, result: ApiResult<unknown>): void {
  if (isFinal(result)) intentKeys.delete(intent);
}

function isFinal(result: ApiResult<unknown>): boolean {
  if (result.ok) return true;
  if (typeof result.status !== "number" || result.status >= 500) return false;
  return result.error.code !== "request_in_progress";
}

function say(userId: string, text: string, tone: Tone): void {
  notices.set(userId, { text, tone });
}
