import { computed, onScopeDispose, ref, toValue, type MaybeRefOrGetter } from "vue";
import { serverNow } from "../state/clock";

export function useCountdown(expiresAt: MaybeRefOrGetter<string>, tickMs = 250) {
  const now = ref(serverNow());
  const remainingMs = computed(() => Math.max(0, Date.parse(toValue(expiresAt)) - now.value));
  const expired = computed(() => remainingMs.value === 0);

  const timer = setInterval(() => {
    now.value = serverNow();
    if (expired.value) clearInterval(timer);
  }, tickMs);

  onScopeDispose(() => clearInterval(timer));

  return { remainingMs, expired };
}
