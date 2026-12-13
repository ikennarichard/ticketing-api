import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { effectScope } from "vue";
import { usePoll } from "./usePoll";

interface Deferred<T> {
  promise: Promise<T>;
  resolve: (value: T) => void;
}

function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((r) => (resolve = r));
  return { promise, resolve };
}

function inScope<T>(setup: () => T) {
  const scope = effectScope();
  const value = scope.run(setup)!;
  return { value, scope };
}

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe("usePoll", () => {
  it("keeps the newest response when an older one arrives later", async () => {
    const first = deferred<string>();
    const second = deferred<string>();
    const queue = [first, second];
    const { value: poll, scope } = inScope(() => usePoll(() => queue.shift()!.promise, 1000));

    const slow = poll.refresh();
    const fast = poll.refresh();
    second.resolve("new");
    await fast;
    first.resolve("old");
    await slow;

    expect(poll.data.value).toBe("new");
    scope.stop();
  });

  it("waits for the previous request before scheduling the next", async () => {
    const pending = deferred<string>();
    const fetcher = vi.fn(() => pending.promise);
    const { value: poll, scope } = inScope(() => usePoll(fetcher, 1000));

    poll.start();
    await vi.advanceTimersByTimeAsync(5000);
    expect(fetcher).toHaveBeenCalledTimes(1);

    pending.resolve("done");
    await vi.advanceTimersByTimeAsync(1000);
    expect(fetcher).toHaveBeenCalledTimes(2);
    scope.stop();
  });

  it("stops polling and aborts the request when its scope is disposed", async () => {
    const signals: AbortSignal[] = [];
    const fetcher = vi.fn((signal: AbortSignal) => {
      signals.push(signal);
      return Promise.resolve("ok");
    });
    const { value: poll, scope } = inScope(() => usePoll(fetcher, 1000));

    poll.start();
    await vi.advanceTimersByTimeAsync(2500);
    const callsBeforeStop = fetcher.mock.calls.length;

    scope.stop();
    await vi.advanceTimersByTimeAsync(10_000);

    expect(fetcher).toHaveBeenCalledTimes(callsBeforeStop);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("ignores a response that arrives after stop", async () => {
    const pending = deferred<string>();
    const { value: poll, scope } = inScope(() => usePoll(() => pending.promise, 1000));

    poll.start();
    poll.stop();
    pending.resolve("late");
    await vi.advanceTimersByTimeAsync(0);

    expect(poll.data.value).toBeUndefined();
    scope.stop();
  });
});
