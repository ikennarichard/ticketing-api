import { shallowReactive } from "vue";
import type { HttpMethod, ResultStatus } from "../api/types";

export interface LogEntry {
  id: number;
  at: number;
  method: HttpMethod;
  path: string;
  userId?: string;
  idempotencyKey?: string;
  status: ResultStatus;
  errorCode?: string;
  replayed: boolean;
  requestId?: string;
  ms: number;
  background: boolean;
}

export const logCapacity = 2000;

export const requestLog = shallowReactive<LogEntry[]>([]);

let nextId = 1;

export function recordRequest(entry: Omit<LogEntry, "id">): void {
  requestLog.unshift({ ...entry, id: nextId++ });
  if (requestLog.length > logCapacity) requestLog.length = logCapacity;
}

export function clearLog(): void {
  requestLog.length = 0;
}
