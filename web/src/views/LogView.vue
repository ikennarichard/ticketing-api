<script setup lang="ts">
import { computed, ref } from "vue";
import { toneOf } from "../api/describe";
import { clearLog, requestLog, type LogEntry } from "../state/requestLog";

type StatusFilter = "all" | "2xx" | "4xx" | "fail";

const showPolls = ref(false);
const userFilter = ref("");
const statusFilter = ref<StatusFilter>("all");

const userOptions = computed(() => {
  const ids = new Set<string>();
  for (const entry of requestLog) if (entry.userId) ids.add(entry.userId);
  return [...ids].sort();
});

const rows = computed(() => requestLog.filter(matches));

function matches(entry: LogEntry): boolean {
  if (!showPolls.value && entry.background) return false;
  if (userFilter.value && entry.userId !== userFilter.value) return false;
  return statusFilter.value === "all" || statusGroup(entry) === statusFilter.value;
}

function statusGroup(entry: LogEntry): StatusFilter {
  if (typeof entry.status !== "number" || entry.status >= 500) return "fail";
  return entry.status >= 400 ? "4xx" : "2xx";
}

function time(at: number): string {
  const d = new Date(at);
  const hms = d.toLocaleTimeString(undefined, { hour12: false });
  return `${hms}.${String(d.getMilliseconds()).padStart(3, "0")}`;
}

function short(value?: string): string {
  return value ? value.slice(0, 8) : "";
}
</script>

<template>
  <div class="controls small">
    <label><input v-model="showPolls" type="checkbox" /> polls</label>
    <label>
      <span class="muted">user</span>
      <select v-model="userFilter">
        <option value="">all</option>
        <option v-for="u in userOptions" :key="u" :value="u">{{ u }}</option>
      </select>
    </label>
    <label>
      <span class="muted">status</span>
      <select v-model="statusFilter">
        <option value="all">all</option>
        <option value="2xx">2xx</option>
        <option value="4xx">4xx</option>
        <option value="fail">5xx / network</option>
      </select>
    </label>
    <span class="muted count mono">{{ rows.length }}</span>
    <button @click="clearLog">clear</button>
  </div>

  <div class="table-wrap">
    <table class="mono small">
      <thead>
        <tr>
          <th>time</th>
          <th>method</th>
          <th>path</th>
          <th>user</th>
          <th>key</th>
          <th class="num">status</th>
          <th>code</th>
          <th>replay</th>
          <th class="num">ms</th>
          <th>request id</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="entry in rows" :key="entry.id">
          <td class="muted">{{ time(entry.at) }}</td>
          <td>{{ entry.method }}</td>
          <td class="path">{{ entry.path }}</td>
          <td>{{ entry.userId ?? "" }}</td>
          <td class="muted" :title="entry.idempotencyKey">{{ short(entry.idempotencyKey) }}</td>
          <td class="num" :class="`tone-${toneOf(entry.status)}`">{{ entry.status }}</td>
          <td class="muted">{{ entry.errorCode ?? "" }}</td>
          <td>{{ entry.replayed ? "yes" : "" }}</td>
          <td class="num">{{ entry.ms.toFixed(1) }}</td>
          <td class="muted" :title="entry.requestId">{{ entry.requestId ?? "" }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<style scoped>
.controls {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: var(--s-2) var(--s-4);
  padding-bottom: var(--s-3);
  border-bottom: 1px solid var(--rule);
}

.controls label {
  display: flex;
  align-items: baseline;
  gap: var(--s-2);
}

.count {
  margin-left: auto;
}

.table-wrap {
  overflow-x: auto;
}

table {
  width: 100%;
  border-collapse: collapse;
  white-space: nowrap;
}

th {
  text-align: left;
  font-weight: 400;
  color: var(--grey-1);
  padding: var(--s-2) var(--s-3) var(--s-2) 0;
  border-bottom: 1px solid var(--rule);
}

td {
  padding: var(--s-1) var(--s-3) var(--s-1) 0;
  border-bottom: 1px solid var(--rule);
}

.num {
  text-align: right;
}

.path {
  max-width: 40ch;
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>
