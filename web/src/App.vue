<script setup lang="ts">
import { computed, ref, watch } from "vue";
import SeatsView from "./views/SeatsView.vue";
import LogView from "./views/LogView.vue";
import { eventId } from "./state/event";

const tabs = [
  { id: "seats", label: "Seats", component: SeatsView },
  { id: "log", label: "Log", component: LogView },
];

const active = ref(tabFromHash());
const current = computed(() => tabs.find((t) => t.id === active.value)?.component ?? SeatsView);

watch(active, (id) => history.replaceState(null, "", `#${id}`));

function tabFromHash(): string {
  const id = location.hash.slice(1);
  return tabs.some((t) => t.id === id) ? id : "seats";
}

function changeEvent(e: Event): void {
  const value = (e.target as HTMLInputElement).value.trim();
  if (value !== "") eventId.value = value;
}
</script>

<template>
  <header class="bar">
    <div class="brand">
      <strong>ticketing</strong>
      <label class="event small">
        <span class="muted">event</span>
        <input class="mono" :value="eventId" spellcheck="false" @change="changeEvent" />
      </label>
    </div>
    <nav>
      <a
        v-for="tab in tabs"
        :key="tab.id"
        :href="`#${tab.id}`"
        :aria-current="tab.id === active ? 'page' : undefined"
        @click.prevent="active = tab.id"
      >
        {{ tab.label }}
      </a>
    </nav>
  </header>
  <main>
    <KeepAlive>
      <component :is="current" />
    </KeepAlive>
  </main>
</template>

<style scoped>
.bar {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  gap: var(--s-4);
  padding: var(--s-3) var(--s-4);
  border-bottom: 1px solid var(--rule);
}

.brand {
  display: flex;
  align-items: baseline;
  gap: var(--s-4);
  min-width: 0;
}

.event {
  display: flex;
  align-items: baseline;
  gap: var(--s-2);
  min-width: 0;
}

.event input {
  width: 34ch;
  max-width: 100%;
}

nav {
  display: flex;
  gap: var(--s-4);
}

nav a {
  color: var(--grey-1);
  text-decoration: none;
  padding-bottom: 2px;
  border-bottom: 1px solid transparent;
}

nav a:hover {
  color: var(--ink);
}

nav a[aria-current="page"] {
  color: var(--ink);
  border-bottom-color: var(--ink);
}

main {
  padding: var(--s-4);
}

@media (max-width: 640px) {
  .bar,
  .brand {
    flex-wrap: wrap;
  }

  .event input {
    width: 100%;
  }
}
</style>
