import { ref, watch } from "vue";

const storageKey = "ticketing.eventId";
const defaultEventId = import.meta.env.VITE_EVENT_ID ?? "e1";

export const eventId = ref(readStored() ?? defaultEventId);

watch(eventId, (id) => {
  try {
    localStorage.setItem(storageKey, id);
  } catch {
    return;
  }
});

function readStored(): string | null {
  try {
    return localStorage.getItem(storageKey);
  } catch {
    return null;
  }
}
