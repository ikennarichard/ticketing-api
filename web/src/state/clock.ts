import { ref } from "vue";

const maxSamples = 10;
const dateHeaderResolutionMs = 1000;
const samples: number[] = [];

export const serverOffsetMs = ref(0);

export function observeServerDate(header: string | null, sentAt: number, receivedAt: number): void {
  if (!header) return;
  const serverMs = Date.parse(header);
  if (Number.isNaN(serverMs)) return;

  const midpoint = (sentAt + receivedAt) / 2;
  samples.push(serverMs + dateHeaderResolutionMs / 2 - midpoint);
  if (samples.length > maxSamples) samples.shift();
  serverOffsetMs.value = samples.reduce((sum, s) => sum + s, 0) / samples.length;
}

export function serverNow(): number {
  return Date.now() + serverOffsetMs.value;
}
