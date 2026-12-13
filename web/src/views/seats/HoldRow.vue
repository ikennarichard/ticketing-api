<script setup lang="ts">
import { computed } from "vue";
import { useCountdown } from "../../composables/useCountdown";
import { confirm, dismiss, pendingHolds, release, type SessionHold } from "../../state/session";

const props = defineProps<{ hold: SessionHold }>();

const { remainingMs, expired } = useCountdown(() => props.hold.expires_at);
const busy = computed(() => pendingHolds.has(props.hold.hold_id));

const clock = computed(() => {
  const total = Math.ceil(remainingMs.value / 1000);
  const minutes = Math.floor(total / 60);
  const seconds = String(total % 60).padStart(2, "0");
  return `${minutes}:${seconds}`;
});
</script>

<template>
  <div class="hold small">
    <span class="mono label">{{ hold.label }}</span>
    <span class="mono" :class="expired ? 'muted' : 'tone-alert'">{{ expired ? "expired" : clock }}</span>
    <span class="actions">
      <template v-if="!expired">
        <button :disabled="busy" @click="confirm(hold.hold_id)">confirm</button>
        <button :disabled="busy" @click="release(hold.hold_id)">release</button>
      </template>
      <button v-else :disabled="busy" @click="dismiss(hold.hold_id)">dismiss</button>
    </span>
  </div>
</template>

<style scoped>
.hold {
  display: grid;
  grid-template-columns: 4ch 6ch 1fr;
  align-items: center;
  gap: var(--s-2);
  padding: var(--s-1) 0;
  border-bottom: 1px solid var(--rule);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--s-1);
}
</style>
