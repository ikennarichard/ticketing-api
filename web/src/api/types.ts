export type SeatStatus = "available" | "held" | "booked";

export interface Seat {
  seat_id: string;
  label: string;
  status: SeatStatus;
}

export interface Hold {
  hold_id: string;
  event_id: string;
  seat_id: string;
  expires_at: string;
}

export interface Booking {
  booking_id: string;
  event_id: string;
  seat_id: string;
  user_id: string;
  created_at: string;
}

export interface ApiError {
  code: string;
  message: string;
}

export type HttpMethod = "GET" | "POST" | "DELETE";

export type ResultStatus = number | "network_error" | "aborted";

interface ResultMeta {
  ms: number;
  replayed: boolean;
  requestId?: string;
  raw: string;
}

export type ApiResult<T> =
  | (ResultMeta & { ok: true; status: number; data: T })
  | (ResultMeta & { ok: false; status: ResultStatus; error: ApiError });
