<script setup lang="ts">
import { computed } from "vue";
import type { Seat } from "../../api/types";
import { heldBy, pendingSeats } from "../../state/session";

type CellState = "available" | "held" | "booked" | "mine" | "pending" | "stale";

const props = defineProps<{ seats: Seat[]; userId: string }>();
const emit = defineEmits<{ pick: [seat: Seat] }>();

const rows = computed(() => {
  const groups = new Map<string, Seat[]>();
  for (const seat of props.seats) {
    const row = /^[A-Za-z]+/.exec(seat.label)?.[0] ?? "";
    const group = groups.get(row) ?? [];
    group.push(seat);
    groups.set(row, group);
  }
  return [...groups].map(([name, seats]) => ({ name, seats: [...seats].sort(bySeatNumber) }));
});

function bySeatNumber(a: Seat, b: Seat): number {
  return seatNumber(a) - seatNumber(b) || a.label.localeCompare(b.label);
}

function seatNumber(seat: Seat): number {
  return Number(/\d+$/.exec(seat.label)?.[0] ?? 0);
}

function stateOf(seat: Seat): CellState {
  if (pendingSeats.has(seat.seat_id)) return "pending";
  const mine = heldBy(seat.seat_id)?.userId === props.userId;
  if (mine && seat.status === "available") return "stale";
  if (mine) return "mine";
  return seat.status;
}

function titleOf(seat: Seat): string {
  const holder = heldBy(seat.seat_id)?.userId;
  const parts = [seat.label, `server: ${seat.status}`];
  if (holder) parts.push(`held by ${holder} in this session`);
  return parts.join(" · ");
}

const legend: { state: CellState; label: string }[] = [
  { state: "available", label: "available" },
  { state: "held", label: "held" },
  { state: "mine", label: "yours" },
  { state: "booked", label: "booked" },
  { state: "pending", label: "pending" },
  { state: "stale", label: "stale" },
];
</script>

<template>
  <div class="grid">
    <div v-for="row in rows" :key="row.name" class="row">
      <span class="row-name mono small muted">{{ row.name }}</span>
      <button
        v-for="seat in row.seats"
        :key="seat.seat_id"
        class="seat mono"
        :class="stateOf(seat)"
        :title="titleOf(seat)"
        :disabled="stateOf(seat) === 'pending'"
        @click="emit('pick', seat)"
      >
        {{ seat.label }}
      </button>
    </div>
  </div>

  <ul class="legend small">
    <li v-for="item in legend" :key="item.state">
      <span class="swatch" :class="item.state" />
      <span class="muted">{{ item.label }}</span>
    </li>
  </ul>
</template>

<style scoped>
.grid {
  display: flex;
  flex-direction: column;
  gap: var(--s-1);
  overflow-x: auto;
  padding-bottom: var(--s-2);
}

.row {
  display: flex;
  align-items: center;
  gap: var(--s-1);
}

.row-name {
  width: var(--s-6);
  flex: none;
}

.seat,
.swatch {
  border: 1px solid var(--ink);
  background: transparent;
  transition: background-color 150ms, border-color 150ms;
}

.seat {
  flex: none;
  width: var(--seat);
  height: var(--seat);
  padding: 0;
  font-size: 10px;
}

.seat:hover:not(:disabled) {
  background: transparent;
  color: var(--ink);
  outline: 1px solid var(--ink);
  outline-offset: 1px;
}

.held {
  background: var(--hatch);
}

.seat.held:hover:not(:disabled) {
  background: var(--hatch);
}

.mine,
.seat.mine:hover:not(:disabled) {
  background: var(--accent);
  border-color: var(--accent);
  color: var(--paper);
}

.booked,
.seat.booked:hover:not(:disabled) {
  background: var(--ink);
  color: var(--paper);
}

.pending,
.seat.pending:disabled {
  border-style: dashed;
  border-color: var(--grey-1);
  color: var(--grey-1);
}

.stale,
.seat.stale:hover:not(:disabled) {
  --hatch-ink: var(--accent);
  background: var(--hatch);
  border-color: var(--accent);
  color: var(--ink);
}

.legend {
  display: flex;
  flex-wrap: wrap;
  gap: var(--s-2) var(--s-4);
  list-style: none;
  margin: var(--s-4) 0 0;
  padding: var(--s-3) 0 0;
  border-top: 1px solid var(--rule);
}

.legend li {
  display: flex;
  align-items: center;
  gap: var(--s-2);
}

.swatch {
  display: inline-block;
  width: 12px;
  height: 12px;
}
</style>
