<script setup lang="ts">
import { computed, onActivated, onDeactivated, watch } from "vue";
import { listSeats } from "../api/endpoints";
import { describe } from "../api/describe";
import { usePoll } from "../composables/usePoll";
import { eventId } from "../state/event";
import { currentUser, holdSeat } from "../state/session";
import type { Seat } from "../api/types";
import SeatGrid from "./seats/SeatGrid.vue";
import BuyerPanel from "./seats/BuyerPanel.vue";

const pollIntervalMs = 1000;

const poll = usePoll(async (signal) => {
  const result = await listSeats(eventId.value, signal);
  if (!result.ok) throw new Error(describe(result));
  return result.data;
}, pollIntervalMs);

onActivated(poll.start);
onDeactivated(poll.stop);
watch(eventId, () => {
  poll.data.value = undefined;
  void poll.refresh();
});

const seats = computed(() => poll.data.value ?? []);

async function pick(seat: Seat): Promise<void> {
  await holdSeat(eventId.value, seat, currentUser.value);
  void poll.refresh();
}
</script>

<template>
  <div class="layout">
    <section class="map">
      <p v-if="poll.error.value" class="tone-alert small mono">{{ poll.error.value }}</p>
      <SeatGrid v-if="seats.length" :seats="seats" :user-id="currentUser" @pick="pick" />
    </section>
    <BuyerPanel class="panel" />
  </div>
</template>

<style scoped>
.layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 300px;
  gap: var(--s-6);
}

.panel {
  border-left: 1px solid var(--rule);
  padding-left: var(--s-6);
}

@media (max-width: 800px) {
  .layout {
    grid-template-columns: minmax(0, 1fr);
  }

  .panel {
    border-left: 0;
    border-top: 1px solid var(--rule);
    padding-left: 0;
    padding-top: var(--s-4);
  }
}
</style>
