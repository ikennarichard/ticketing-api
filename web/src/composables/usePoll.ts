import { onScopeDispose, ref, shallowRef } from "vue";

export type Fetcher<T> = (signal: AbortSignal) => Promise<T>;

export function usePoll<T>(fetcher: Fetcher<T>, intervalMs: number) {
  const data = shallowRef<T>();
  const error = ref<string>();
  const updatedAt = ref<number>();

  let running = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const inFlight = new Set<AbortController>();
  let issued = 0;
  let applied = 0;

  async function fetchOnce(): Promise<void> {
    const seq = ++issued;
    const controller = new AbortController();
    inFlight.add(controller);
    try {
      const value = await fetcher(controller.signal);
      if (seq <= applied || controller.signal.aborted) return;
      applied = seq;
      data.value = value;
      error.value = undefined;
      updatedAt.value = Date.now();
    } catch (err) {
      if (seq <= applied || controller.signal.aborted) return;
      applied = seq;
      error.value = err instanceof Error ? err.message : String(err);
    } finally {
      inFlight.delete(controller);
    }
  }

  async function loop(): Promise<void> {
    await fetchOnce();
    if (running) timer = setTimeout(loop, intervalMs);
  }

  function start(): void {
    if (running) return;
    running = true;
    void loop();
  }

  function stop(): void {
    running = false;
    clearTimeout(timer);
    for (const controller of inFlight) controller.abort();
  }

  function refresh(): Promise<void> {
    return fetchOnce();
  }

  onScopeDispose(stop);

  return { data, error, updatedAt, start, stop, refresh };
}
